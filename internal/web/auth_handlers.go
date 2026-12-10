package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"congdoan/internal/auth"
	"congdoan/internal/store"
)

// ---------------------------------------------------------------- helpers

func auditActor(s *Session) string {
	if s == nil {
		return "anonymous"
	}
	return s.Username
}

func auditRole(s *Session) string {
	if s == nil {
		return "-"
	}
	return s.Role
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	return next
}

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,32}$`)

// loginView is the data of the sign-in page.
type loginView struct {
	page
	Next       string
	Username   string
	Bootstrap  bool
	NoAuth     bool
	MFASetup   bool
	ServerName string
}

// mfaView is the data of the second-factor page.
type mfaView struct {
	page
	Next     string
	Username string
}

// profileView is the self-service account page.
type profileView struct {
	page
	Account      *store.User
	MustReset    bool
	MFARequired  bool
	RecoveryLeft int
	JustChanged  bool
}

// mfaSetupView drives TOTP enrolment.
type mfaSetupView struct {
	page
	Secret        string
	OtpURL        string
	QR            template.URL // data: URI with a PNG QR code
	RecoveryCodes []string
	Confirming    bool
	Enabled       bool
	RecoveryLeft  int
}

// usersView lists accounts for administrators.
type usersView struct {
	page
	Users     []store.User
	AdminCnt  int
	Total     int
	MFAOn     int
	LoggedIn  int64
	SelfID    int64
	ResetPass string
}

// userFormView creates or edits an account.
type userFormView struct {
	page
	IsNew    bool
	Account  store.User
	Roles    []roleOption
	SelfEdit bool
	Error    string
}

type roleOption struct {
	Value string
	Label string
	Hint  string
}

func roleOptions() []roleOption {
	return []roleOption{
		{auth.RoleAdmin, auth.RoleLabel(auth.RoleAdmin), "Toàn quyền: số liệu, người dùng, nhập sổ, tắt ứng dụng"},
		{auth.RoleAccountant, auth.RoleLabel(auth.RoleAccountant), "Nhập/sửa số liệu thu chi, nhập sổ tháng, xuất báo cáo"},
		{auth.RoleViewer, auth.RoleLabel(auth.RoleViewer), "Chỉ xem báo cáo và tra cứu, không sửa dữ liệu"},
	}
}

// auditView shows the security log.
type auditView struct {
	page
	Entries []store.AuditEntry
	Filter  string
}

// ---------------------------------------------------------------- sign in

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if sess := s.session(r); sess != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p := s.basePage(r, "", "Đăng nhập")
	notice, _ := s.store.Setting(settingBootstrapSeen)
	v := &loginView{page: p, Next: safeNext(r.URL.Query().Get("next")),
		Bootstrap: notice != "", NoAuth: s.auth.cfg.NoAuth, ServerName: "CongDoan-CFC"}
	s.render(w, "login.html", v)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	next := safeNext(r.FormValue("next"))
	key := s.auth.throttleKey(r, username)

	render := func(msg string) {
		p := s.basePage(r, "", "Đăng nhập")
		p.Err = msg
		s.render(w, "login.html", &loginView{page: p, Next: next, Username: username,
			NoAuth: s.auth.cfg.NoAuth, ServerName: "CongDoan-CFC"})
	}

	if s.auth.locked(key) {
		s.store.Audit(store.AuditEntry{Actor: username, Action: "login.locked", IP: clientIP(r), Status: "blocked"})
		render(ErrTooManyAttempts.Error())
		return
	}
	u, err := s.auth.Verify(username, password)
	if err != nil {
		s.auth.recordFail(key)
		s.store.Audit(store.AuditEntry{Actor: username, Action: "login.failed",
			Detail: err.Error(), IP: clientIP(r), Status: "fail"})
		render(err.Error())
		return
	}
	s.auth.resetFails(key)

	if u.MFAEnabled {
		if err := s.auth.StartMFAChallenge(w, u); err != nil {
			s.renderError(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		http.Redirect(w, r, "/login/mfa?next="+urlEscape(next), http.StatusSeeOther)
		return
	}
	if err := s.auth.StartSession(w, u); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "login.ok",
		Detail: "mật khẩu", IP: clientIP(r), Status: "ok"})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleMFALoginPage(w http.ResponseWriter, r *http.Request) {
	if s.session(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	pending := s.auth.PendingMFA(r)
	if pending == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	p := s.basePage(r, "", "Xác thực 2 lớp")
	s.render(w, "mfa.html", &mfaView{page: p, Username: pending.Username,
		Next: safeNext(r.URL.Query().Get("next"))})
}

func (s *Server) handleMFALogin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	pending := s.auth.PendingMFA(r)
	if pending == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	code := strings.TrimSpace(r.FormValue("code"))
	next := safeNext(r.FormValue("next"))
	u, err := s.store.UserByID(pending.UserID)
	if err != nil || u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	render := func(msg string) {
		p := s.basePage(r, "", "Xác thực 2 lớp")
		p.Err = msg
		s.render(w, "mfa.html", &mfaView{page: p, Username: u.Username, Next: next})
	}

	ok := auth.ValidateTOTP(u.TOTPSecret, code, time.Now())
	if !ok {
		// try a single-use recovery code
		if idx := auth.MatchRecoveryCode(u.RecoveryCodes, code); idx >= 0 {
			remaining := append(append([]string{}, u.RecoveryCodes[:idx]...), u.RecoveryCodes[idx+1:]...)
			if err := s.store.SetUserMFA(u.ID, u.TOTPSecret, true, remaining); err == nil {
				ok = true
				u.RecoveryCodes = remaining
				s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role,
					Action: "mfa.recovery_used", Detail: fmt.Sprintf("còn %d mã", len(remaining)),
					IP: clientIP(r), Status: "ok"})
			}
		}
	}
	if !ok {
		s.auth.recordFail(s.auth.throttleKey(r, u.Username))
		s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "mfa.failed",
			IP: clientIP(r), Status: "fail"})
		render("Mã xác thực không đúng hoặc đã hết hạn")
		return
	}
	s.auth.resetFails(s.auth.throttleKey(r, u.Username))
	if err := s.auth.StartSession(w, u); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "login.ok",
		Detail: "mật khẩu + MFA", IP: clientIP(r), Status: "ok"})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	s.auth.clearCookies(w)
	if sess != nil {
		s.store.Audit(store.AuditEntry{Actor: sess.Username, Role: sess.Role,
			Action: "logout", IP: clientIP(r), Status: "ok"})
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// ---------------------------------------------------------------- API auth

func (s *Server) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTP     string `json:"totp"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	key := s.auth.throttleKey(r, req.Username)
	if s.auth.locked(key) {
		writeJSONStatus(w, http.StatusTooManyRequests, map[string]any{"error": ErrTooManyAttempts.Error()})
		return
	}
	u, err := s.auth.Verify(req.Username, req.Password)
	if err != nil {
		s.auth.recordFail(key)
		s.store.Audit(store.AuditEntry{Actor: req.Username, Action: "api.login.failed",
			Detail: err.Error(), IP: clientIP(r), Status: "fail"})
		writeJSONStatus(w, http.StatusUnauthorized, map[string]any{"error": err.Error()})
		return
	}
	if u.MFAEnabled {
		code := strings.TrimSpace(req.TOTP)
		if code == "" {
			writeJSONStatus(w, http.StatusUnauthorized, map[string]any{
				"error": "tài khoản yêu cầu MFA: gửi kèm mã TOTP trong trường \"totp\"", "mfa_required": true})
			return
		}
		ok := auth.ValidateTOTP(u.TOTPSecret, code, time.Now())
		if !ok {
			if idx := auth.MatchRecoveryCode(u.RecoveryCodes, code); idx >= 0 {
				remaining := append(append([]string{}, u.RecoveryCodes[:idx]...), u.RecoveryCodes[idx+1:]...)
				_ = s.store.SetUserMFA(u.ID, u.TOTPSecret, true, remaining)
				ok = true
			}
		}
		if !ok {
			s.auth.recordFail(key)
			writeJSONStatus(w, http.StatusUnauthorized, map[string]any{"error": "mã MFA không đúng"})
			return
		}
	}
	s.auth.resetFails(key)
	token, exp, err := s.auth.BearerToken(u)
	if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_ = s.store.TouchLogin(u.ID)
	s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "api.login.ok",
		IP: clientIP(r), Status: "ok"})
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"token": token, "token_type": "Bearer",
		"expires_at": exp.Format(time.RFC3339),
		"user": map[string]any{"id": u.ID, "username": u.Username,
			"display_name": u.DisplayName, "role": u.Role, "role_label": auth.RoleLabel(u.Role),
			"mfa": u.MFAEnabled},
	})
}

func (s *Server) handleAPIMe(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		writeJSONStatus(w, http.StatusUnauthorized, map[string]any{"error": "cần đăng nhập"})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"id": sess.UserID, "username": sess.Username, "display_name": sess.Name,
		"role": sess.Role, "role_label": sess.RoleLabel(), "mfa": sess.MFA,
		"can_write": sess.CanWrite(), "is_admin": sess.IsAdmin(),
		"expires_at": sess.Expires.Format(time.RFC3339),
	})
}

func decodeJSON(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<16)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("JSON không hợp lệ")
	}
	return nil
}

// ---------------------------------------------------------------- profile

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	u, err := s.store.UserByID(sess.UserID)
	if err != nil || u == nil {
		http.Redirect(w, r, "/logout", http.StatusSeeOther)
		return
	}
	p := s.basePage(r, "profile", "Tài khoản của tôi")
	s.render(w, "profile.html", &profileView{page: p, Account: u,
		MustReset:    u.PasswordGen || r.URL.Query().Get("must") == "1",
		MFARequired:  s.auth.cfg.RequireMFA && !u.MFAEnabled,
		RecoveryLeft: len(u.RecoveryCodes),
		JustChanged:  r.URL.Query().Get("ok") == "1"})
}

func (s *Server) handleProfilePassword(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.store.UserByID(sess.UserID)
	if err != nil || u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	current := r.FormValue("current")
	newPass := r.FormValue("new_password")
	confirm := r.FormValue("confirm")

	fail := func(msg string) {
		s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "password.change",
			Detail: msg, IP: clientIP(r), Status: "fail"})
		p := s.basePage(r, "profile", "Tài khoản của tôi")
		p.Err = msg
		s.render(w, "profile.html", &profileView{page: p, Account: u, MustReset: true,
			RecoveryLeft: len(u.RecoveryCodes)})
	}
	if !s.auth.cfg.NoAuth && !auth.VerifyPassword(u.PasswordHash, current) {
		fail("Mật khẩu hiện tại không đúng")
		return
	}
	if newPass != confirm {
		fail("Mật khẩu xác nhận không khớp")
		return
	}
	hash, err := auth.HashPassword(newPass)
	if err != nil {
		fail(err.Error())
		return
	}
	if err := s.store.SetPassword(u.ID, hash, false); err != nil {
		fail(err.Error())
		return
	}
	u.PasswordHash = hash
	u.PasswordGen = false
	u.TokenVersion++
	_ = s.store.DeleteSetting(settingBootstrapSeen)
	s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "password.change",
		IP: clientIP(r), Status: "ok"})
	// re-issue the cookie so the current browser keeps working
	_ = s.auth.StartSession(w, u)
	http.Redirect(w, r, "/profile?ok=1", http.StatusSeeOther)
}

// ---------------------------------------------------------------- MFA setup

func (s *Server) handleMFASetupPage(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	u, err := s.store.UserByID(sess.UserID)
	if err != nil || u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	p := s.basePage(r, "profile", "Xác thực 2 lớp")
	v := &mfaSetupView{page: p, Enabled: u.MFAEnabled, RecoveryLeft: len(u.RecoveryCodes)}
	if !u.MFAEnabled {
		if pending, ok := s.auth.getPendingMFA(u.ID); ok {
			v.Secret = pending.secret
			v.OtpURL = auth.OtpAuthURL(s.auth.cfg.Issuer, u.Username, pending.secret)
			v.QR = template.URL(qrDataURI(v.OtpURL))
			v.Confirming = true
		}
	}
	s.render(w, "mfa_setup.html", v)
}

func (s *Server) handleMFASetupStart(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	secret := auth.NewTOTPSecret()
	codes := auth.NewRecoveryCodes(10)
	hashed := make([]string, 0, len(codes))
	for _, c := range codes {
		hashed = append(hashed, auth.HashRecoveryCode(c))
	}
	s.auth.putPendingMFA(sess.UserID, secret, hashed, codes)
	http.Redirect(w, r, "/profile/mfa", http.StatusSeeOther)
}

func (s *Server) handleMFASetupConfirm(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	pending, ok := s.auth.getPendingMFA(sess.UserID)
	if !ok {
		s.redirect(w, r, "/profile/mfa", "err", "Phiên thiết lập đã hết hạn, vui lòng thử lại")
		return
	}
	code := strings.TrimSpace(r.FormValue("code"))
	if !auth.ValidateTOTP(pending.secret, code, time.Now()) {
		p := s.basePage(r, "profile", "Xác thực 2 lớp")
		p.Err = "Mã xác thực không đúng, vui lòng thử lại"
		s.render(w, "mfa_setup.html", &mfaSetupView{page: p, Secret: pending.secret,
			OtpURL:     auth.OtpAuthURL(s.auth.cfg.Issuer, sess.Username, pending.secret),
			QR:         template.URL(qrDataURI(auth.OtpAuthURL(s.auth.cfg.Issuer, sess.Username, pending.secret))),
			Confirming: true})
		return
	}
	if err := s.store.SetUserMFA(sess.UserID, pending.secret, true, pending.codes); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.auth.dropPendingMFA(sess.UserID)
	// refresh the cookie so the new token_version is valid
	if u, err := s.store.UserByID(sess.UserID); err == nil && u != nil {
		_ = s.auth.StartSession(w, u)
	}
	s.store.Audit(store.AuditEntry{Actor: sess.Username, Role: sess.Role, Action: "mfa.enabled",
		IP: clientIP(r), Status: "ok"})
	// show the recovery codes exactly once (only hashes are persisted)
	p := s.basePage(r, "profile", "Xác thực 2 lớp")
	s.render(w, "mfa_setup.html", &mfaSetupView{page: p, Enabled: true,
		RecoveryCodes: pending.plain, RecoveryLeft: len(pending.codes)})
}

func (s *Server) handleMFADisable(w http.ResponseWriter, r *http.Request) {
	sess := s.session(r)
	if sess == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.store.UserByID(sess.UserID)
	if err != nil || u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	password := r.FormValue("password")
	code := strings.TrimSpace(r.FormValue("code"))
	if !s.auth.cfg.NoAuth && !auth.VerifyPassword(u.PasswordHash, password) {
		s.redirect(w, r, "/profile/mfa", "err", "Mật khẩu không đúng")
		return
	}
	if !auth.ValidateTOTP(u.TOTPSecret, code, time.Now()) &&
		auth.MatchRecoveryCode(u.RecoveryCodes, code) < 0 {
		s.redirect(w, r, "/profile/mfa", "err", "Mã xác thực không đúng")
		return
	}
	if err := s.store.SetUserMFA(u.ID, "", false, nil); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	u.MFAEnabled = false
	u.TOTPSecret = ""
	u.RecoveryCodes = nil
	u.TokenVersion++
	_ = s.auth.StartSession(w, u)
	s.store.Audit(store.AuditEntry{Actor: u.Username, Role: u.Role, Action: "mfa.disabled",
		IP: clientIP(r), Status: "ok"})
	s.redirect(w, r, "/profile", "msg", "Đã tắt xác thực 2 lớp")
}

// ---------------------------------------------------------------- users (admin)

func (s *Server) handleUsersPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	users, err := s.store.Users()
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	p := s.basePage(r, "users", "Người dùng & phân quyền")
	sess := s.session(r)
	v := &usersView{page: p, Users: users, Total: len(users), SelfID: sess.UserID}
	for _, u := range users {
		if u.Role == auth.RoleAdmin && !u.Disabled {
			v.AdminCnt++
		}
		if u.MFAEnabled {
			v.MFAOn++
		}
	}
	s.render(w, "users.html", v)
}

func (s *Server) handleUserNewPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	p := s.basePage(r, "users", "Thêm người dùng")
	s.render(w, "user_form.html", &userFormView{page: p, IsNew: true,
		Account: store.User{Role: auth.RoleViewer, PasswordGen: true}, Roles: roleOptions()})
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	name := strings.TrimSpace(r.FormValue("display_name"))
	role := r.FormValue("role")
	password := r.FormValue("password")

	fail := func(msg string) {
		p := s.basePage(r, "users", "Thêm người dùng")
		s.render(w, "user_form.html", &userFormView{page: p, IsNew: true, Error: msg,
			Account: store.User{Username: username, DisplayName: name, Role: role},
			Roles:   roleOptions()})
	}
	if !usernameRe.MatchString(username) {
		fail("Tên đăng nhập 3–32 ký tự, chỉ dùng chữ, số và . _ -")
		return
	}
	if len([]rune(name)) < 2 {
		fail("Tên hiển thị quá ngắn")
		return
	}
	if !auth.ValidRole(role) {
		fail("Vai trò không hợp lệ")
		return
	}
	if existing, _ := s.store.UserByUsername(username); existing != nil {
		fail("Tên đăng nhập đã tồn tại")
		return
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		fail(err.Error())
		return
	}
	u := &store.User{Username: username, DisplayName: name, Role: role,
		PasswordHash: hash, PasswordGen: false}
	if _, err := s.store.CreateUser(u); err != nil {
		fail(err.Error())
		return
	}
	sess := s.session(r)
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: "user.create", Target: username, Detail: "vai trò " + role,
		IP: clientIP(r), Status: "ok"})
	s.redirect(w, r, "/users", "msg", "Đã tạo người dùng "+username)
}

func (s *Server) handleUserEditPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Mã người dùng không hợp lệ")
		return
	}
	u, err := s.store.UserByID(id)
	if err != nil || u == nil {
		s.renderError(w, r, http.StatusNotFound, "Không tìm thấy người dùng")
		return
	}
	p := s.basePage(r, "users", "Sửa người dùng")
	sess := s.session(r)
	s.render(w, "user_form.html", &userFormView{page: p, Account: *u,
		Roles: roleOptions(), SelfEdit: sess.UserID == u.ID})
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Mã người dùng không hợp lệ")
		return
	}
	u, err := s.store.UserByID(id)
	if err != nil || u == nil {
		s.renderError(w, r, http.StatusNotFound, "Không tìm thấy người dùng")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	sess := s.session(r)
	name := strings.TrimSpace(r.FormValue("display_name"))
	role := r.FormValue("role")
	disabled := r.FormValue("disabled") == "1"

	if !auth.ValidRole(role) {
		s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", "Vai trò không hợp lệ")
		return
	}
	if len([]rune(name)) < 2 {
		s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", "Tên hiển thị quá ngắn")
		return
	}
	if sess.UserID == u.ID && role != auth.RoleAdmin {
		s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", "Không thể tự hạ quyền của chính mình")
		return
	}
	if sess.UserID == u.ID && disabled {
		s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", "Không thể tự vô hiệu hoá tài khoản của mình")
		return
	}
	// keep at least one enabled admin
	if u.Role == auth.RoleAdmin && !u.Disabled && (role != auth.RoleAdmin || disabled) {
		if n, _ := s.store.CountActiveAdmins(); n <= 1 {
			s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", "Phải còn ít nhất một quản trị viên đang hoạt động")
			return
		}
	}

	u.DisplayName = name
	u.Role = role
	u.Disabled = disabled
	if newPass := r.FormValue("new_password"); newPass != "" {
		hash, err := auth.HashPassword(newPass)
		if err != nil {
			s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", err.Error())
			return
		}
		u.PasswordHash = hash
		u.PasswordGen = false
		u.TokenVersion++
		s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
			Action: "user.reset_password", Target: u.Username, IP: clientIP(r), Status: "ok"})
	}
	if r.FormValue("reset_mfa") == "1" && u.MFAEnabled {
		u.MFAEnabled = false
		u.TOTPSecret = ""
		u.RecoveryCodes = nil
		s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
			Action: "user.reset_mfa", Target: u.Username, IP: clientIP(r), Status: "ok"})
	}
	if r.FormValue("revoke_sessions") == "1" {
		u.TokenVersion++
	}
	if err := s.store.UpdateUser(u); err != nil {
		s.redirect(w, r, fmt.Sprintf("/users/%d", id), "err", err.Error())
		return
	}
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: "user.update", Target: u.Username,
		Detail: fmt.Sprintf("vai trò=%s, khoá=%v", role, disabled), IP: clientIP(r), Status: "ok"})
	s.redirect(w, r, "/users", "msg", "Đã cập nhật người dùng "+u.Username)
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Mã người dùng không hợp lệ")
		return
	}
	sess := s.session(r)
	if sess.UserID == id {
		s.redirect(w, r, "/users", "err", "Không thể xoá tài khoản đang đăng nhập")
		return
	}
	u, err := s.store.UserByID(id)
	if err != nil || u == nil {
		s.redirect(w, r, "/users", "err", "Không tìm thấy người dùng")
		return
	}
	if u.Role == auth.RoleAdmin && !u.Disabled {
		if n, _ := s.store.CountActiveAdmins(); n <= 1 {
			s.redirect(w, r, "/users", "err", "Phải còn ít nhất một quản trị viên đang hoạt động")
			return
		}
	}
	if err := s.store.DeleteUser(id); err != nil {
		s.redirect(w, r, "/users", "err", err.Error())
		return
	}
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: "user.delete", Target: u.Username, IP: clientIP(r), Status: "ok"})
	s.redirect(w, r, "/users", "msg", "Đã xoá người dùng "+u.Username)
}

// ---------------------------------------------------------------- audit page

func (s *Server) handleAuditPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	filter := strings.TrimSpace(r.URL.Query().Get("q"))
	entries, err := s.store.AuditLog(400)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if filter != "" {
		lower := strings.ToLower(filter)
		kept := entries[:0]
		for _, e := range entries {
			if strings.Contains(strings.ToLower(e.Actor+" "+e.Action+" "+e.Target+" "+e.Detail), lower) {
				kept = append(kept, e)
			}
		}
		entries = kept
	}
	p := s.basePage(r, "audit", "Nhật ký bảo mật")
	s.render(w, "audit.html", &auditView{page: p, Entries: entries, Filter: filter})
}
