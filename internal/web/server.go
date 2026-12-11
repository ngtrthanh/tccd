package web

import (
	"bytes"
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"strconv"
	"strings"
	"sync"
	"time"

	"congdoan/internal/auth"
	"congdoan/internal/importer"
	"congdoan/internal/store"
)

//go:embed templates/*.html assets/*
var assetsFS embed.FS

// Runtime is the desktop-app runtime information shown in the UI.
type Runtime struct {
	Version string
	Port    int
	Desktop bool
	DataDir string
	DBPath  string
}

// Server is the web application.
type Server struct {
	store   *store.Store
	dataDir string
	tmpl    map[string]*template.Template
	runtime Runtime
	quit    func()
	auth    *Auth
	mu      sync.RWMutex
	acl     aclState
	bind    string
}

// SetRuntime publishes version/port/desktop information to the templates.
func (s *Server) SetRuntime(rt Runtime) { s.runtime = rt }

// SetQuit installs the graceful-shutdown hook used by the /quit page.
func (s *Server) SetQuit(fn func()) { s.quit = fn }

// Runtime exposes version/port/desktop information to the templates.
func (s *Server) SetBind(addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bind = addr
}

// BindAddr is the TCP address the server listens on.
func (s *Server) BindAddr() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bind
}

// LedgerDir is the folder scanned for monthly .xlsx ledgers.
func (s *Server) LedgerDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dataDir
}

// SetLedgerDir changes the scanned folder (persisted by the caller).
func (s *Server) SetLedgerDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dataDir = dir
}

// ConfigureAuth adjusts the security configuration before serving.
func (s *Server) ConfigureAuth(fn func(*AuthConfig)) {
	cfg := s.auth.cfg
	fn(&cfg)
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = auth.SessionTTL
	}
	s.auth.cfg = cfg
}

var pageNames = []string{
	"dashboard.html", "summary.html", "activities.html", "activity_detail.html",
	"activity_form.html", "monthly.html", "savings.html", "import.html",
	"error.html", "quit.html", "login.html", "mfa.html", "profile.html",
	"mfa_setup.html", "users.html", "user_form.html", "audit.html", "settings.html",
}

// New builds the server, parses all templates and prepares authentication.
func New(st *store.Store, dataDir string) (*Server, error) {
	s := &Server{store: st, dataDir: dataDir, tmpl: map[string]*template.Template{}}
	for _, name := range pageNames {
		t := template.New(name).Funcs(templateFuncs())
		t, err := t.ParseFS(assetsFS, "templates/layout.html", "templates/partials.html", "templates/"+name)
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", name, err)
		}
		s.tmpl[name] = t
	}
	a, err := NewAuth(st, AuthConfig{Issuer: "CFC CongDoan", SessionTTL: auth.SessionTTL})
	if err != nil {
		return nil, fmt.Errorf("khởi tạo xác thực: %w", err)
	}
	s.auth = a
	if err := s.ReloadIPAllowlist(); err != nil {
		return nil, fmt.Errorf("nạp danh sách IP: %w", err)
	}
	return s, nil
}

// Handler returns the HTTP router.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", s.handleDashboard)
	mux.HandleFunc("GET /summary", s.handleSummary)
	mux.HandleFunc("GET /summary.csv", s.handleSummaryCSV)
	mux.HandleFunc("POST /summary/edit", s.handleSummaryEdit)

	mux.HandleFunc("GET /activities", s.handleActivities)
	mux.HandleFunc("GET /activities.csv", s.handleActivitiesCSV)
	mux.HandleFunc("GET /activities/new", s.handleActivityNew)
	mux.HandleFunc("POST /activities", s.handleActivityCreate)
	mux.HandleFunc("GET /activities/{id}", s.handleActivityDetail)
	mux.HandleFunc("POST /activities/{id}", s.handleActivityUpdate)
	mux.HandleFunc("POST /activities/{id}/delete", s.handleActivityDelete)

	mux.HandleFunc("GET /monthly", s.handleMonthlyLatest)
	mux.HandleFunc("GET /monthly/{period}", s.handleMonthly)
	// sổ tháng: nhập liệu & vòng đời kỳ
	mux.HandleFunc("POST /monthly/{period}/revenue", s.handleMonthRevenue)
	mux.HandleFunc("POST /monthly/{period}/other", s.handleMonthOther)
	mux.HandleFunc("POST /monthly/{period}/add", s.handleMonthAdd)
	mux.HandleFunc("POST /monthly/{period}/bulk", s.handleMonthBulk)
	mux.HandleFunc("POST /monthly/{period}/balances", s.handleMonthBalances)
	mux.HandleFunc("POST /monthly/{period}/next", s.handleMonthNext)
	mux.HandleFunc("POST /monthly/{period}/lock", s.handleMonthLock)
	mux.HandleFunc("POST /monthly/{period}/unlock", s.handleMonthUnlock)

	mux.HandleFunc("GET /savings", s.handleSavings)
	mux.HandleFunc("GET /import", s.handleImportPage)
	mux.HandleFunc("POST /import/scan", s.handleImportScan)
	mux.HandleFunc("POST /import/folder", s.handleImportFolder)

	mux.HandleFunc("GET /quit", s.handleQuitPage)
	mux.HandleFunc("POST /quit", s.handleQuit)
	mux.HandleFunc("POST /api/quit", s.handleQuit)

	// --- authentication & account management
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLogin)
	mux.HandleFunc("GET /login/mfa", s.handleMFALoginPage)
	mux.HandleFunc("POST /login/mfa", s.handleMFALogin)
	mux.HandleFunc("POST /logout", s.handleLogout)
	mux.HandleFunc("POST /api/login", s.handleAPILogin)
	mux.HandleFunc("GET /api/me", s.handleAPIMe)
	mux.HandleFunc("GET /profile", s.handleProfile)
	mux.HandleFunc("POST /profile/password", s.handleProfilePassword)
	mux.HandleFunc("GET /profile/mfa", s.handleMFASetupPage)
	mux.HandleFunc("POST /profile/mfa/start", s.handleMFASetupStart)
	mux.HandleFunc("POST /profile/mfa/confirm", s.handleMFASetupConfirm)
	mux.HandleFunc("POST /profile/mfa/disable", s.handleMFADisable)
	mux.HandleFunc("GET /users", s.handleUsersPage)
	mux.HandleFunc("GET /users/new", s.handleUserNewPage)
	mux.HandleFunc("POST /users", s.handleUserCreate)
	mux.HandleFunc("GET /users/{id}", s.handleUserEditPage)
	mux.HandleFunc("POST /users/{id}", s.handleUserUpdate)
	mux.HandleFunc("POST /users/{id}/delete", s.handleUserDelete)
	mux.HandleFunc("GET /audit", s.handleAuditPage)
	mux.HandleFunc("GET /settings", s.handleSettingsPage)
	mux.HandleFunc("POST /settings", s.handleSettingsSave)

	mux.HandleFunc("GET /api/summary", s.apiSummary)
	mux.HandleFunc("GET /api/monthly/{period}", s.apiMonthly)
	mux.HandleFunc("GET /api/activities", s.apiActivities)
	mux.HandleFunc("GET /api/categories", s.apiCategories)
	mux.HandleFunc("GET /api/periods", s.apiPeriods)
	mux.HandleFunc("GET /api/report", s.apiReport)
	mux.HandleFunc("GET /api/health", s.apiHealth)

	staticFS, _ := fs.Sub(assetsFS, "assets")
	mux.Handle("GET /static/", http.StripPrefix("/static/",
		cacheControl(http.FileServer(http.FS(staticFS)))))

	return logRequests(securityHeaders(s.ipACL(s.auth.Middleware(mux))))
}

// ---------------------------------------------------------------- auth helpers

func (s *Server) session(r *http.Request) *Session { return sessionFrom(r) }

// requireWrite guards data-modifying routes (admin + accountant).
func (s *Server) requireWrite(w http.ResponseWriter, r *http.Request) bool {
	sess := s.session(r)
	if sess != nil && sess.CanWrite() {
		return true
	}
	writeForbidden(w, r, "tài khoản của bạn chỉ được xem dữ liệu")
	return false
}

// requireAdmin guards user management, audit and shutdown routes.
func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	sess := s.session(r)
	if sess != nil && sess.IsAdmin() {
		return true
	}
	writeForbidden(w, r, "chỉ quản trị viên được thực hiện thao tác này")
	return false
}

func writeForbidden(w http.ResponseWriter, r *http.Request, msg string) {
	if wantsJSON(r) {
		writeJSONStatus(w, http.StatusForbidden, map[string]any{"error": msg})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, `<!doctype html><html lang="vi"><head><meta charset="utf-8">
<title>Không có quyền</title><link rel="stylesheet" href="/static/style.css"></head>
<body><main class="wrap"><section class="card center-card">
<div class="big-icon">⊗</div><h1>Không có quyền</h1>
<p class="muted">%s</p><div class="center-actions">
<a class="btn ghost" href="/">Về tổng quan</a></div>
</section></main></body></html>`, template.HTMLEscapeString(msg))
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func urlEscape(s string) string {
	return url.QueryEscape(s)
}

// securityHeaders mirrors the hardening used by the OrgAxis build style:
// loopback-only app serving self-hosted assets.
func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self' 'unsafe-inline'; connect-src 'self'; base-uri 'none'; object-src 'none'")
		h.ServeHTTP(w, r)
	})
}

func cacheControl(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=300")
		h.ServeHTTP(w, r)
	})
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		h.ServeHTTP(sw, r)
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			log.Printf("%s %s → %d (%s)", r.Method, r.URL.RequestURI(), sw.status, time.Since(start).Round(time.Millisecond))
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// ---------------------------------------------------------------- rendering

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	t, ok := s.tmpl[name]
	if !ok {
		http.Error(w, "template not found: "+name, http.StatusInternalServerError)
		return
	}
	// Render into a buffer first: a broken template must never emit a
	// truncated page with a 200 status.
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout.html", data); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "lỗi hiển thị trang: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, code int, msg string) {
	log.Printf("lỗi %d %s %s: %s", code, r.Method, r.URL.Path, msg)
	p := s.basePage(r, "", "Lỗi")
	p.Err = msg
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if t, ok := s.tmpl["error.html"]; ok {
		_ = t.ExecuteTemplate(w, "layout.html", p)
		return
	}
	fmt.Fprintf(w, "<h1>%d</h1><p>%s</p>", code, template.HTMLEscapeString(msg))
}

// appID identifies this application in /api/health so a second launch can
// detect a running instance instead of starting another server.
const appID = "congdoan"

// basePage assembles the common template data.
func (s *Server) basePage(r *http.Request, nav, title string) page {
	q := r.URL.Query()
	p := page{Title: title, Nav: nav, Query: q, Msg: q.Get("msg"), Err: q.Get("err"),
		DataDir: s.dataDir, DBPath: s.store.Path, Path: r.URL.Path,
		Version: s.runtime.Version, Port: s.runtime.Port, Desktop: s.runtime.Desktop,
		NoAuth:     s.auth != nil && s.auth.cfg.NoAuth,
		RequireMFA: s.auth != nil && s.auth.cfg.RequireMFA}
	if sess := s.session(r); sess != nil {
		p.User = sess
		p.CanWrite = sess.CanWrite()
		p.IsAdmin = sess.IsAdmin()
	} else {
		p.Anon = true
	}
	p.Year = s.resolveYear(q.Get("year"))
	years, err := s.store.Years()
	if err == nil {
		p.Years = years
	}
	if p.Year > 0 {
		found := false
		for _, y := range p.Years {
			if y == p.Year {
				found = true
			}
		}
		if !found {
			p.Years = append([]int{p.Year}, p.Years...)
		}
	}
	return p
}

func (s *Server) resolveYear(raw string) int {
	if v, err := strconv.Atoi(raw); err == nil && v > 1900 && v < 2200 {
		return v
	}
	years, err := s.store.Years()
	if err == nil && len(years) > 0 {
		return years[0]
	}
	return time.Now().Year()
}

// ---------------------------------------------------------------- dashboard

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	p := s.basePage(r, "dashboard", "Tổng quan")
	v, err := s.buildDashboard(p.Year, p)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.render(w, "dashboard.html", v)
}

// ---------------------------------------------------------------- summary / BCTC

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	p := s.basePage(r, "summary", "Báo cáo tài chính công đoàn")
	v, err := s.buildBCTC(p.Year, p)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.render(w, "summary.html", v)
}

func (s *Server) handleSummaryEdit(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.redirect(w, r, "/summary", "err", err.Error())
		return
	}
	period := r.FormValue("period")
	if s.store.IsLocked(period) {
		s.backToMonth(w, r, period, "", "kỳ "+periodLabel(period)+" đã khoá sổ")
		return
	}
	code := r.FormValue("line_code")
	amount, err := parseMoney(r.FormValue("amount"))
	if err != nil || period == "" || code == "" {
		s.redirect(w, r, "/summary?year="+r.FormValue("year"), "err", "Số liệu không hợp lệ")
		return
	}
	if err := s.store.UpdateSummaryAmount(period, code, amount); err != nil {
		s.redirect(w, r, "/summary?year="+r.FormValue("year"), "err", err.Error())
		return
	}
	s.redirect(w, r, "/summary?year="+r.FormValue("year"), "msg",
		"Đã cập nhật "+store.BookLineLabel(code)+" kỳ "+periodLabel(period))
}

func (s *Server) handleSummaryCSV(w http.ResponseWriter, r *http.Request) {
	p := s.basePage(r, "summary", "BCTC")
	v, err := s.buildBCTC(p.Year, p)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="BCTC-cong-doan-%d.csv"`, p.Year))
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	defer cw.Flush()
	head := []string{"Nội dung"}
	for _, m := range v.Months {
		head = append(head, periodLabel(m.Period))
	}
	head = append(head, "Lũy kế năm")
	_ = cw.Write(head)
	for _, row := range v.Rows {
		rec := []string{row.Label}
		for _, m := range v.Months {
			rec = append(rec, strconv.FormatInt(row.Values[m.Period], 10))
		}
		rec = append(rec, strconv.FormatInt(row.YTD, 10))
		_ = cw.Write(rec)
	}
}

// ---------------------------------------------------------------- activities

func (s *Server) parseFilter(r *http.Request) (store.TxFilter, int) {
	q := r.URL.Query()
	f := store.TxFilter{
		Year:       s.resolveYear(q.Get("year")),
		Period:     q.Get("period"),
		Section:    q.Get("section"),
		Category:   q.Get("category"),
		Department: q.Get("dept"),
		Search:     strings.TrimSpace(q.Get("q")),
		GiftOnly:   q.Get("gift") == "1",
		Sort:       q.Get("sort"),
		Limit:      50,
	}
	if v, err := parseMoney(q.Get("min")); err == nil {
		f.MinAmount = v
	}
	if v, err := parseMoney(q.Get("max")); err == nil {
		f.MaxAmount = v
	}
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v <= 500 {
		f.Limit = v
	}
	pageno, _ := strconv.Atoi(q.Get("page"))
	if pageno < 1 {
		pageno = 1
	}
	return f, pageno
}

func (s *Server) handleActivities(w http.ResponseWriter, r *http.Request) {
	f, pageno := s.parseFilter(r)
	p := s.basePage(r, "activities", "Sổ hoạt động / thu chi")
	v, err := s.buildActivities(f, pageno, p)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.render(w, "activities.html", v)
}

func (s *Server) handleActivitiesCSV(w http.ResponseWriter, r *http.Request) {
	f, _ := s.parseFilter(r)
	f.Limit, f.Offset = 100000, 0
	rows, _, _, err := s.store.Transactions(f)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="hoat-dong-cong-doan.csv"`)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	defer cw.Flush()
	_ = cw.Write([]string{"Kỳ", "Sổ", "Nhóm hoạt động", "Nội dung", "Bộ phận", "Số tiền (VND)", "Ghi chú", "Nguồn"})
	for _, t := range rows {
		_ = cw.Write([]string{t.Period, t.BookSection, t.CategoryName, t.Description,
			t.Department, strconv.FormatInt(t.Amount, 10), t.Note, t.Source})
	}
}

func (s *Server) handleActivityDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Mã dòng không hợp lệ")
		return
	}
	t, err := s.store.TxByID(id)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if t == nil {
		s.renderError(w, r, http.StatusNotFound, "Không tìm thấy dòng hoạt động")
		return
	}
	p := s.basePage(r, "activities", t.Description)
	cats, _ := s.store.Categories()
	periods, _ := s.store.Periods(0)
	s.render(w, "activity_detail.html", &activityDetailView{page: p, Tx: t, Categories: cats,
		Periods:  periods,
		Sections: []string{"Thăm hỏi", "HĐ phong trào", "Hành chính", "Chi khác"},
	})
}

func (s *Server) handleActivityNew(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	p := s.basePage(r, "activities", "Thêm dòng thu chi")
	cats, _ := s.store.Categories()
	periods, _ := s.store.Periods(0)
	preset := r.URL.Query().Get("period")
	if preset == "" && len(periods) > 0 {
		preset = periods[0].Period
	}
	s.render(w, "activity_form.html", &activityFormView{
		page: p, IsNew: true, Categories: cats, Periods: periods,
		Tx: store.Tx{Period: preset, BookSection: "HĐ phong trào", Source: "manual"},
	})
}

func (s *Server) activityFromForm(r *http.Request) (*store.Tx, error) {
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	amount, err := parseMoney(r.FormValue("amount"))
	if err != nil {
		return nil, fmt.Errorf("số tiền không hợp lệ")
	}
	period := strings.TrimSpace(r.FormValue("period"))
	if period == "" {
		return nil, fmt.Errorf("chưa chọn kỳ")
	}
	t, err := time.Parse("2006-01", period)
	if err != nil {
		return nil, fmt.Errorf("kỳ phải có dạng YYYY-MM")
	}
	desc := strings.TrimSpace(r.FormValue("description"))
	if desc == "" {
		return nil, fmt.Errorf("nội dung không được để trống")
	}
	cat := r.FormValue("category")
	if cat == "" {
		cat = importer.ClassifyBySection(r.FormValue("book_section"), desc)
	}
	return &store.Tx{
		Period: period, Year: t.Year(), Month: int(t.Month()),
		BookSection: r.FormValue("book_section"), CategoryCode: cat,
		Description: desc, Department: strings.TrimSpace(r.FormValue("department")),
		Amount: amount, Note: strings.TrimSpace(r.FormValue("note")), Source: "manual",
	}, nil
}

func (s *Server) handleActivityCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	t, err := s.activityFromForm(r)
	if err != nil {
		s.redirect(w, r, "/activities/new", "err", err.Error())
		return
	}
	if s.store.IsLocked(t.Period) {
		s.redirect(w, r, "/activities/new", "err", "kỳ "+periodLabel(t.Period)+" đã khoá sổ")
		return
	}
	id, err := s.store.CreateTx(t)
	if err != nil {
		s.redirect(w, r, "/activities/new", "err", err.Error())
		return
	}
	s.redirect(w, r, "/activities", "msg", fmt.Sprintf("Đã thêm dòng #%d (%s đồng)", id, vnd(t.Amount)))
}

func (s *Server) handleActivityUpdate(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Mã dòng không hợp lệ")
		return
	}
	t, err := s.activityFromForm(r)
	if err != nil {
		s.redirect(w, r, fmt.Sprintf("/activities/%d", id), "err", err.Error())
		return
	}
	if s.store.IsLocked(t.Period) {
		s.redirect(w, r, fmt.Sprintf("/activities/%d", id), "err", "kỳ "+periodLabel(t.Period)+" đã khoá sổ")
		return
	}
	t.ID = id
	if err := s.store.UpdateTx(t); err != nil {
		s.redirect(w, r, fmt.Sprintf("/activities/%d", id), "err", err.Error())
		return
	}
	s.redirect(w, r, fmt.Sprintf("/activities/%d", id), "msg", "Đã lưu thay đổi")
}

func (s *Server) handleActivityDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Mã dòng không hợp lệ")
		return
	}
	if tx, err := s.store.TxByID(id); err == nil && tx != nil && s.store.IsLocked(tx.Period) {
		s.redirect(w, r, "/activities", "err", "kỳ "+periodLabel(tx.Period)+" đã khoá sổ")
		return
	}
	if err := s.store.DeleteTx(id); err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	s.redirect(w, r, "/activities", "msg", "Đã xoá dòng hoạt động")
}

// ---------------------------------------------------------------- monthly

func (s *Server) handleMonthlyLatest(w http.ResponseWriter, r *http.Request) {
	periods, err := s.store.Periods(0)
	if err != nil || len(periods) == 0 {
		s.renderError(w, r, http.StatusNotFound, "Chưa có kỳ nào trong CSDL")
		return
	}
	http.Redirect(w, r, "/monthly/"+periods[0].Period, http.StatusSeeOther)
}

func (s *Server) handleMonthly(w http.ResponseWriter, r *http.Request) {
	period := r.PathValue("period")
	p := s.basePage(r, "monthly", "Sổ tháng "+periodLabel(period))
	v, err := s.buildMonthly(period, p)
	if err != nil {
		s.renderError(w, r, http.StatusNotFound, err.Error())
		return
	}
	s.render(w, "monthly.html", v)
}

// ---------------------------------------------------------------- savings

func (s *Server) handleSavings(w http.ResponseWriter, r *http.Request) {
	p := s.basePage(r, "savings", "Tiết kiệm & lãi")
	year, _ := strconv.Atoi(r.URL.Query().Get("y"))
	v, err := s.buildSavings(year, p)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if year > 0 {
		v.Year = year
	}
	s.render(w, "savings.html", v)
}

// ---------------------------------------------------------------- import

func (s *Server) handleImportPage(w http.ResponseWriter, r *http.Request) {
	p := s.basePage(r, "import", "Nhập / quét sổ tháng")
	periods, _ := s.store.Periods(0)
	logs, _ := s.store.ImportLogs(40)
	s.render(w, "import.html", &importView{page: p, Periods: periods, Logs: logs,
		LedgersDir: s.LedgerDir()})
}

// handleImportFolder stores the folder that is scanned for monthly ledgers.
func (s *Server) handleImportFolder(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	dir := strings.TrimSpace(r.FormValue("ledgers_dir"))
	dir = strings.Trim(dir, "\"'")
	if dir == "" {
		s.redirect(w, r, "/import", "err", "Chưa nhập thư mục")
		return
	}
	abs := dir
	if a, err := filepath.Abs(dir); err == nil {
		abs = a
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		s.redirect(w, r, "/import", "err", "Thư mục không tồn tại hoặc không truy cập được: "+abs)
		return
	}
	if err := s.store.SetSetting(store.SettingLedgersDir, abs); err != nil {
		s.redirect(w, r, "/import", "err", err.Error())
		return
	}
	s.SetLedgerDir(abs)
	sess := s.session(r)
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: "settings.ledgers_dir", Target: abs, IP: clientIP(r), Status: "ok"})
	s.redirect(w, r, "/import", "msg", "Đã đặt thư mục sổ tháng: "+abs)
}

func (s *Server) handleImportScan(w http.ResponseWriter, r *http.Request) {
	if !s.requireWrite(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	p := s.basePage(r, "import", "Kết quả quét sổ tháng")
	opts := importer.Options{OnlyMissing: r.FormValue("only_missing") == "1"}
	im := &importer.Importer{Store: s.store, Opts: opts}
	results, err := im.ScanDir(s.LedgerDir())
	if err != nil {
		p.Err = "Không quét được thư mục " + s.LedgerDir() + ": " + err.Error()
		periods, _ := s.store.Periods(0)
		logs, _ := s.store.ImportLogs(40)
		s.render(w, "import.html", &importView{page: p, Periods: periods, Logs: logs,
			LedgersDir: s.LedgerDir()})
		return
	}
	v := &importView{page: p, Scanned: true, ScannedAt: time.Now().Format("02/01/2006 15:04:05"),
		Found: len(results), LedgersDir: s.LedgerDir()}
	for _, res := range results {
		row := importResultRow{File: res.File, Period: res.Period, Status: res.Status,
			Message: res.Message, TxCount: res.TxCount, Lines: res.Lines,
			Deposits: res.Deposits, Warnings: res.Warnings, ManualLost: res.ManualLost,
			Diffs: res.Diffs}
		for _, d := range res.Diffs {
			if d != 0 {
				row.DiffTotal++
			}
		}
		switch res.Status {
		case "ok":
			v.Imported++
		case "skipped":
			v.Skipped++
		default:
			v.Failed++
		}
		v.Results = append(v.Results, row)
	}
	if v.Periods, err = s.store.Periods(0); err != nil {
		p.Err = err.Error()
	}
	if v.Logs, err = s.store.ImportLogs(40); err != nil {
		p.Err = err.Error()
	}
	s.render(w, "import.html", v)
}

// ---------------------------------------------------------------- JSON API

func (s *Server) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Printf("json: %v", err)
	}
}

func (s *Server) apiSummary(w http.ResponseWriter, r *http.Request) {
	year := s.resolveYear(r.URL.Query().Get("year"))
	yt, err := s.store.YearSummary(year)
	if err != nil {
		s.writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	months, _ := s.store.MonthlyTotals(year)
	sections, _ := s.store.SectionTotals(year)
	cats, _ := s.store.CategoryTotals(year, 0)
	depts, _ := s.store.DepartmentTotals(year, true)
	rec, _ := s.store.Reconciliation(year)
	balance := s.lastBalances(months)
	s.writeJSON(w, 200, map[string]any{
		"year": year, "totals": yt, "months": months, "sections": sections,
		"categories": cats, "departments": depts, "balances": balance,
		"reconciliation": rec,
	})
}

func (s *Server) apiMonthly(w http.ResponseWriter, r *http.Request) {
	period := r.PathValue("period")
	per, err := s.store.PeriodByCode(period)
	if err != nil || per == nil {
		s.writeJSON(w, 404, map[string]string{"error": "kỳ " + period + " không tồn tại"})
		return
	}
	lines, _ := s.store.SummaryLines(per.Year)
	var perLines []store.SummaryLine
	for _, l := range lines {
		if l.Period == period {
			perLines = append(perLines, l)
		}
	}
	txs, total, sum, _ := s.store.Transactions(store.TxFilter{Period: period, Limit: 1000})
	balances, _ := s.store.BalanceItems(period)
	cats, _ := s.store.CategoryTotals(per.Year, per.Month)
	s.writeJSON(w, 200, map[string]any{
		"period": per, "book_lines": perLines, "activities": txs,
		"activity_count": total, "activity_total": sum,
		"balances": balances, "categories": cats,
	})
}

func (s *Server) apiActivities(w http.ResponseWriter, r *http.Request) {
	f, pageno := s.parseFilter(r)
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 5000 {
		f.Limit = v
	} else {
		f.Limit = 200
	}
	f.Offset = (pageno - 1) * f.Limit
	rows, total, sum, err := s.store.Transactions(f)
	if err != nil {
		s.writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.writeJSON(w, 200, map[string]any{
		"filter": f, "count": total, "sum": sum, "page": pageno, "limit": f.Limit,
		"rows": rows,
	})
}

func (s *Server) apiCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := s.store.Categories()
	if err != nil {
		s.writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.writeJSON(w, 200, cats)
}

func (s *Server) apiPeriods(w http.ResponseWriter, r *http.Request) {
	periods, err := s.store.Periods(0)
	if err != nil {
		s.writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.writeJSON(w, 200, periods)
}

func (s *Server) apiHealth(w http.ResponseWriter, r *http.Request) {
	// public probe (used by the single-instance detector): minimal information
	if s.session(r) == nil {
		s.writeJSON(w, 200, map[string]any{
			"app": appID, "version": s.runtime.Version, "status": "ok",
			"port": s.runtime.Port, "auth_required": !s.auth.cfg.NoAuth,
		})
		return
	}
	years, _ := s.store.Years()
	periods, _ := s.store.Periods(0)
	s.writeJSON(w, 200, map[string]any{
		"app": appID, "version": s.runtime.Version, "status": "ok",
		"port": s.runtime.Port, "desktop": s.runtime.Desktop,
		"db": s.store.Path, "data_dir": s.runtime.DataDir, "ledgers": s.LedgerDir(),
		"years": years, "periods": len(periods), "time": time.Now().Format(time.RFC3339),
	})
}

// apiReport mirrors the standalone JSON activity report.
func (s *Server) apiReport(w http.ResponseWriter, r *http.Request) {
	year := s.resolveYear(r.URL.Query().Get("year"))
	withLedger := r.URL.Query().Get("ledger") != "0"
	rep, err := BuildReport(s.store, year, withLedger)
	if err != nil {
		s.writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	s.writeJSON(w, 200, rep)
}

// ---------------------------------------------------------------- helpers
func (s *Server) redirect(w http.ResponseWriter, r *http.Request, path, key, msg string) {
	u, err := url.Parse(path)
	if err != nil {
		http.Redirect(w, r, path, http.StatusSeeOther)
		return
	}
	q := u.Query()
	q.Set(key, msg)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// parseMoney accepts "1.234.567", "1234567", "-100000" and "1 234 567".
func parseMoney(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	}
	repl := strings.NewReplacer(".", "", ",", "", " ", "", "đ", "", "₫", "", "_", "")
	s = repl.Replace(s)
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("số tiền không hợp lệ: %q", s)
	}
	if neg {
		v = -v
	}
	return v, nil
}
