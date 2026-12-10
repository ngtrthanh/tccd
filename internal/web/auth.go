package web

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"congdoan/internal/auth"
	"congdoan/internal/store"
)

const (
	cookieSession = "cd_auth"
	cookieMFA     = "cd_mfa"

	settingJWTSecret     = "jwt_secret"
	settingBootstrapSeen = "bootstrap_notice"
)

// Errors returned by the credential check.
var (
	ErrInvalidCredentials = errors.New("tên đăng nhập hoặc mật khẩu không đúng")
	ErrAccountDisabled    = errors.New("tài khoản đã bị vô hiệu hoá")
	ErrTooManyAttempts    = errors.New("quá nhiều lần đăng nhập sai, vui lòng thử lại sau")
)

// AuthConfig controls the security behaviour of the server.
type AuthConfig struct {
	NoAuth     bool          // disable authentication entirely (loopback dev only)
	RequireMFA bool          // force every account to enrol a TOTP authenticator
	Issuer     string        // label shown in authenticator apps
	SessionTTL time.Duration // JWT lifetime (default 8h)
}

// Session is the authenticated identity for one request.
type Session struct {
	UserID        int64
	Username      string
	Name          string
	Role          string
	MFA           bool
	Expires       time.Time
	MustReset     bool
	MustEnrollMFA bool
}

// CanWrite reports whether the session may modify financial data.
func (s *Session) CanWrite() bool { return s != nil && auth.CanWrite(s.Role) }

// IsAdmin reports whether the session has administrative rights.
func (s *Session) IsAdmin() bool { return s != nil && auth.IsAdmin(s.Role) }

// RoleLabel is the Vietnamese label of the session role.
func (s *Session) RoleLabel() string { return auth.RoleLabel(s.Role) }

type sessionKey struct{}

type failState struct {
	count  int
	first  time.Time
	locked time.Time
}

// Auth owns the JWT secret, login throttling and session cookies.
type Auth struct {
	store  *store.Store
	secret []byte
	cfg    AuthConfig
	dummy  string

	mu      sync.Mutex
	fails   map[string]*failState
	pending map[int64]pendingMFA
}

type pendingMFA struct {
	secret  string
	expires time.Time
	codes   []string // hashes stored in the database
	plain   []string // plaintext shown to the user exactly once
}

// NewAuth loads (or creates) the signing secret and prepares the service.
func NewAuth(st *store.Store, cfg AuthConfig) (*Auth, error) {
	secret, err := st.Setting(settingJWTSecret)
	if err != nil {
		return nil, err
	}
	if len(secret) < 32 {
		secret = auth.RandomToken(32)
		if err := st.SetSetting(settingJWTSecret, secret); err != nil {
			return nil, err
		}
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = auth.SessionTTL
	}
	dummy, _ := auth.HashPassword(auth.RandomToken(9))
	return &Auth{
		store:   st,
		secret:  []byte(secret),
		cfg:     cfg,
		dummy:   dummy,
		fails:   map[string]*failState{},
		pending: map[int64]pendingMFA{},
	}, nil
}

// Config returns the active configuration.
func (a *Auth) Config() AuthConfig { return a.cfg }

// ---------------------------------------------------------------- cookies

func (a *Auth) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

func (a *Auth) setCookie(w http.ResponseWriter, name, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
	})
}

func (a *Auth) clearCookies(w http.ResponseWriter) {
	a.setCookie(w, cookieSession, "", -1)
	a.setCookie(w, cookieMFA, "", -1)
}

// ---------------------------------------------------------------- tokens

func (a *Auth) issue(w http.ResponseWriter, u *store.User, purpose string, ttl time.Duration) error {
	claims := auth.Claims{
		Subject:      u.ID,
		Username:     u.Username,
		Name:         u.DisplayName,
		Role:         u.Role,
		TokenVersion: u.TokenVersion,
		MFA:          u.MFAEnabled,
		Purpose:      purpose,
		IssuedAt:     time.Now().Unix(),
		ExpiresAt:    time.Now().Add(ttl).Unix(),
	}
	token, err := auth.Sign(a.secret, claims)
	if err != nil {
		return err
	}
	name := cookieSession
	if purpose == auth.PurposeMFA {
		name = cookieMFA
	}
	a.setCookie(w, name, token, int(ttl.Seconds()))
	return nil
}

// StartSession issues the full session cookie.
func (a *Auth) StartSession(w http.ResponseWriter, u *store.User) error {
	a.clearCookies(w)
	if err := a.issue(w, u, auth.PurposeSession, a.cfg.SessionTTL); err != nil {
		return err
	}
	return a.store.TouchLogin(u.ID)
}

// StartMFAChallenge issues the short-lived token between password and TOTP.
func (a *Auth) StartMFAChallenge(w http.ResponseWriter, u *store.User) error {
	return a.issue(w, u, auth.PurposeMFA, auth.MFAStageTTL)
}

// Current resolves and validates the session of a request.
func (a *Auth) Current(r *http.Request) *Session {
	if s := sessionFrom(r); s != nil {
		return s
	}
	token := a.cookie(r, cookieSession)
	if token == "" {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(h), "bearer ") {
			token = strings.TrimSpace(h[7:])
		}
	}
	if token == "" {
		return nil
	}
	claims, err := auth.Verify(a.secret, token)
	if err != nil || claims.Purpose != auth.PurposeSession {
		return nil
	}
	u, err := a.store.UserByID(claims.Subject)
	if err != nil || u == nil || u.Disabled || u.TokenVersion != claims.TokenVersion {
		return nil
	}
	return &Session{
		UserID: u.ID, Username: u.Username, Name: u.DisplayName, Role: u.Role,
		MFA: u.MFAEnabled, Expires: time.Unix(claims.ExpiresAt, 0), MustReset: u.PasswordGen,
		MustEnrollMFA: a.cfg.RequireMFA && !u.MFAEnabled,
	}
}

// PendingMFA returns the identity waiting for its TOTP code.
func (a *Auth) PendingMFA(r *http.Request) *Session {
	token := a.cookie(r, cookieMFA)
	if token == "" {
		return nil
	}
	claims, err := auth.Verify(a.secret, token)
	if err != nil || claims.Purpose != auth.PurposeMFA {
		return nil
	}
	u, err := a.store.UserByID(claims.Subject)
	if err != nil || u == nil || u.Disabled || u.TokenVersion != claims.TokenVersion {
		return nil
	}
	return &Session{UserID: u.ID, Username: u.Username, Name: u.DisplayName, Role: u.Role,
		MFA: u.MFAEnabled, Expires: time.Unix(claims.ExpiresAt, 0)}
}

// BearerToken issues a session JWT for API clients (no cookie).
func (a *Auth) BearerToken(u *store.User) (string, time.Time, error) {
	exp := time.Now().Add(a.cfg.SessionTTL)
	token, err := auth.Sign(a.secret, auth.Claims{
		Subject: u.ID, Username: u.Username, Name: u.DisplayName, Role: u.Role,
		TokenVersion: u.TokenVersion, MFA: u.MFAEnabled, Purpose: auth.PurposeSession,
		IssuedAt: time.Now().Unix(), ExpiresAt: exp.Unix(),
	})
	return token, exp, err
}

// ---------------------------------------------------------------- login

func (a *Auth) throttleKey(r *http.Request, username string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return strings.ToLower(strings.TrimSpace(username)) + "|" + host
}

func (a *Auth) locked(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := a.fails[key]
	if !ok {
		return false
	}
	if !st.locked.IsZero() {
		if time.Since(st.locked) < 5*time.Minute {
			return true
		}
		delete(a.fails, key)
	}
	return false
}

func (a *Auth) recordFail(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.fails[key]
	if st == nil || time.Since(st.first) > 15*time.Minute {
		st = &failState{first: time.Now()}
		a.fails[key] = st
	}
	st.count++
	if st.count >= 5 {
		st.locked = time.Now()
	}
}

func (a *Auth) resetFails(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.fails, key)
}

// Verify checks a username/password pair with timing equalisation.
func (a *Auth) Verify(username, password string) (*store.User, error) {
	u, err := a.store.UserByUsername(username)
	if err != nil {
		return nil, err
	}
	if u == nil {
		auth.VerifyPassword(a.dummy, password) // equalise timing for unknown users
		return nil, ErrInvalidCredentials
	}
	if u.Disabled {
		return nil, ErrAccountDisabled
	}
	if !auth.VerifyPassword(u.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}
	if auth.NeedsRehash(u.PasswordHash) {
		if h, err := auth.HashPassword(password); err == nil {
			_ = a.store.SetPassword(u.ID, h, u.PasswordGen)
		}
	}
	return u, nil
}

// ---------------------------------------------------------------- MFA enrolment

func (a *Auth) putPendingMFA(userID int64, secret string, codes, plain []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending[userID] = pendingMFA{secret: secret, codes: codes, plain: plain,
		expires: time.Now().Add(15 * time.Minute)}
}

func (a *Auth) getPendingMFA(userID int64) (pendingMFA, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.pending[userID]
	if !ok || time.Now().After(p.expires) {
		delete(a.pending, userID)
		return pendingMFA{}, false
	}
	return p, true
}

func (a *Auth) dropPendingMFA(userID int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.pending, userID)
}

// ---------------------------------------------------------------- middleware

// publicPath lists the routes reachable without a session.
func publicPath(p string) bool {
	switch p {
	case "/login", "/login/mfa", "/api/login", "/api/health", "/favicon.ico":
		return true
	}
	return strings.HasPrefix(p, "/static/")
}

func wantsJSON(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return true
	}
	if strings.HasPrefix(r.Header.Get("Accept"), "application/json") {
		return true
	}
	return r.Header.Get("X-Requested-With") == "fetch"
}

// accountPath reports whether a path belongs to the self-service account area,
// which stays reachable while a password change or MFA enrolment is pending.
func accountPath(p string) bool {
	return p == "/profile" || strings.HasPrefix(p, "/profile/") ||
		p == "/logout" || p == "/api/me" || p == "/api/health" ||
		strings.HasPrefix(p, "/static/")
}

// Middleware enforces authentication, forced password change and same-origin
// writes, and injects the session into the request context.
func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		noAuth := a.cfg.NoAuth

		if noAuth {
			sess := &Session{UserID: 0, Username: "local", Name: "Chế độ không xác thực",
				Role: auth.RoleAdmin, MFA: false, Expires: time.Now().Add(time.Hour)}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, sess)))
			return
		}

		if publicPath(path) {
			next.ServeHTTP(w, r)
			return
		}

		sess := a.Current(r)
		if sess == nil {
			if wantsJSON(r) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="congdoan"`)
				writeJSONStatus(w, http.StatusUnauthorized, map[string]any{"error": "cần đăng nhập"})
				return
			}
			target := "/login"
			if path != "/" {
				target += "?next=" + urlEscape(path)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}

		// unsafe methods must come from the same origin (CSRF defence in depth)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			origin := r.Header.Get("Origin")
			site := r.Header.Get("Sec-Fetch-Site")
			sameFetch := site == "same-origin" || site == "none"
			if !sameFetch && origin != "" && !sameOrigin(origin, r.Host) {
				log.Printf("CSRF rejected: origin=%q host=%q sec-fetch-site=%q %s %s",
					origin, r.Host, site, r.Method, r.URL.Path)
				writeForbidden(w, r, "yêu cầu không cùng nguồn (CSRF)")
				return
			}
		}

		// a generated password must be replaced before anything else
		if sess.MustReset && !accountPath(path) {
			if wantsJSON(r) {
				writeJSONStatus(w, http.StatusForbidden, map[string]any{
					"error": "cần đổi mật khẩu trước khi tiếp tục", "action": "change_password"})
				return
			}
			http.Redirect(w, r, "/profile?must=1", http.StatusSeeOther)
			return
		}

		// mandatory MFA: force enrolment before using the app
		if sess.MustEnrollMFA && !accountPath(path) && !strings.HasPrefix(path, "/profile/mfa") {
			if wantsJSON(r) {
				writeJSONStatus(w, http.StatusForbidden, map[string]any{
					"error": "cần thiết lập MFA trước khi tiếp tục", "action": "enrol_mfa"})
				return
			}
			http.Redirect(w, r, "/profile/mfa", http.StatusSeeOther)
			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, sess)))
	})
}

// sameOrigin decides whether a state-changing request comes from the app
// itself. The server only listens on loopback, so any loopback origin (with or
// without a port, 127.0.0.1 / localhost / [::1], possibly rewritten by a local
// antivirus/proxy) counts as same-origin; anything else is cross-site.
func sameOrigin(origin, host string) bool {
	o := strings.ToLower(strings.TrimSpace(origin))
	if o == "" || o == "null" {
		// opaque or stripped Origin: some browsers/extensions send "null" for
		// local pages. Cross-site pages cannot forge a loopback Host header, and
		// the Sec-Fetch-Site check below still applies when present.
		return true
	}
	if i := strings.Index(o, "://"); i >= 0 {
		o = o[i+3:]
	}
	o = strings.TrimRight(strings.TrimSuffix(o, "/"), "/")
	h := strings.ToLower(strings.TrimSpace(host))
	if o == h {
		return true
	}
	if stripPort(o) == stripPort(h) {
		return true
	}
	return loopbackHost(o) && loopbackHost(h)
}

// stripPort removes the port from "host:port" (IPv6 aware).
func stripPort(h string) string {
	if strings.HasPrefix(h, "[") {
		if i := strings.LastIndex(h, "]"); i > 0 {
			return h[:i+1]
		}
		return h
	}
	if i := strings.LastIndex(h, ":"); i >= 0 {
		return h[:i]
	}
	return h
}

// loopbackHost reports whether a host refers to this machine.
func loopbackHost(h string) bool {
	name := strings.Trim(strings.ToLower(stripPort(h)), "[]")
	if name == "localhost" {
		return true
	}
	if ip := net.ParseIP(name); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

func sessionFrom(r *http.Request) *Session {
	if v, ok := r.Context().Value(sessionKey{}).(*Session); ok {
		return v
	}
	return nil
}
