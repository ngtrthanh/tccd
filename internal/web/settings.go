package web

import (
	"net"
	"net/http"
	"strconv"

	"congdoan/internal/store"
)

// settingsView renders the admin security/network page.
type settingsView struct {
	page
	ClientIP    string
	Suggested   string
	Bind        string
	Enabled     bool
	RulesRaw    string
	Rules       []string
	RuleCount   int
	Invalid     []string
	Matched     string
	LanURLs     []string
	AuthOff     bool
	RequireMFA  bool
	SessionNote string
}

func (s *Server) buildSettings(r *http.Request, p page) *settingsView {
	acl := s.aclSnapshot()
	ip := peerIP(r)
	v := &settingsView{
		page: p, ClientIP: ipString(ip), Suggested: SuggestedCIDR(ip),
		Bind: s.BindAddr(), Enabled: acl.Enabled, RulesRaw: acl.Raw,
		Rules: SortedRules(acl.Rules), RuleCount: len(acl.Rules), Invalid: acl.Invalid,
		AuthOff: s.auth.cfg.NoAuth, RequireMFA: s.auth.cfg.RequireMFA,
	}
	if rule := matchRule(acl.Rules, ip); rule != nil {
		v.Matched = rule.String()
	}
	v.LanURLs = localURLs(s.runtime.Port)
	return v
}

func ipString(ip net.IP) string {
	if ip == nil {
		return "?"
	}
	return ip.String()
}

// localURLs lists the addresses other machines could use to reach this app.
func localURLs(port int) []string {
	if port <= 0 {
		return nil
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		if v4 := ipnet.IP.To4(); v4 != nil {
			out = append(out, "http://"+v4.String()+":"+strconv.Itoa(port)+"/")
		}
	}
	return out
}

func (s *Server) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	p := s.basePage(r, "settings", "Cài đặt bảo mật & mạng")
	s.render(w, "settings.html", s.buildSettings(r, p))
}

func (s *Server) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	enabled := r.FormValue("enabled") == "1"
	text := r.FormValue("allowlist")
	sess := s.session(r)

	before := s.aclSnapshot()
	if err := s.SaveIPAllowlist(enabled, text); err != nil {
		s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
			Action: "settings.ip_allowlist", Detail: err.Error(), IP: clientIP(r), Status: "fail"})
		p := s.basePage(r, "settings", "Cài đặt bảo mật & mạng")
		v := s.buildSettings(r, p)
		v.Err = err.Error()
		v.RulesRaw = text
		v.Enabled = enabled
		s.render(w, "settings.html", v)
		return
	}
	after := s.aclSnapshot()
	s.store.Audit(store.AuditEntry{Actor: auditActor(sess), Role: auditRole(sess),
		Action: "settings.ip_allowlist",
		Detail: describeACLChange(before, after), IP: clientIP(r), Status: "ok"})

	msg := "Đã lưu danh sách IP được phép"
	if !enabled {
		msg += " (đang TẮT kiểm tra — mọi IP đều truy cập được)"
	}
	http.Redirect(w, r, "/settings?msg="+urlEscape(msg), http.StatusSeeOther)
}

func describeACLChange(before, after aclState) string {
	state := func(a aclState) string {
		if !a.Enabled {
			return "tắt"
		}
		return "bật (" + strconv.Itoa(len(a.Rules)) + " mục)"
	}
	return state(before) + " → " + state(after)
}
