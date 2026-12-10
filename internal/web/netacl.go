package web

import (
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	"congdoan/internal/store"
)

// IPRule is one entry of the allowlist: a plain address or a CIDR range.
type IPRule struct {
	Raw  string
	IP   net.IP
	Net  *net.IPNet
	CIDR bool
}

// Match reports whether ip is covered by the rule.
func (r IPRule) Match(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if r.CIDR {
		return r.Net.Contains(ip)
	}
	return r.IP.Equal(ip)
}

// String renders the rule the way it is stored.
func (r IPRule) String() string {
	if r.CIDR {
		return r.Net.String()
	}
	return r.IP.String()
}

// ParseIPRules converts free-form text (new lines, commas, semicolons, spaces)
// into rules. Invalid entries are returned separately so the UI can report them.
func ParseIPRules(text string) (rules []IPRule, invalid []string) {
	// strip "# ..." comments (whole line or trailing)
	var clean strings.Builder
	for _, line := range strings.Split(text, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		clean.WriteString(line)
		clean.WriteString("\n")
	}
	fields := strings.FieldsFunc(clean.String(), func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' || r == ' ' || r == '|'
	})
	seen := map[string]bool{}
	for _, raw := range fields {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if strings.HasPrefix(entry, "-") {
			entry = strings.TrimSpace(strings.TrimPrefix(entry, "-")) // tolerate list bullets
			if entry == "" {
				continue
			}
		}
		rule, ok := parseOneRule(entry)
		if !ok {
			invalid = append(invalid, entry)
			continue
		}
		key := rule.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		rules = append(rules, rule)
	}
	return rules, invalid
}

func parseOneRule(entry string) (IPRule, bool) {
	if strings.Contains(entry, "/") {
		_, ipnet, err := net.ParseCIDR(entry)
		if err != nil {
			return IPRule{}, false
		}
		return IPRule{Raw: entry, Net: ipnet, CIDR: true}, true
	}
	ip := net.ParseIP(strings.Trim(entry, "[]"))
	if ip == nil {
		return IPRule{}, false
	}
	return IPRule{Raw: entry, IP: ip}, true
}

// NormalizedIP returns the canonical form of an address (IPv4-mapped IPv6
// addresses are folded to plain IPv4 so ::ffff:127.0.0.1 matches 127.0.0.1).
func NormalizedIP(ip net.IP) net.IP {
	if ip == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip
}

// matchRule returns the first rule that covers ip (nil when none does).
func matchRule(rules []IPRule, ip net.IP) *IPRule {
	ip = NormalizedIP(ip)
	for i := range rules {
		if rules[i].Match(ip) {
			return &rules[i]
		}
	}
	return nil
}

// isLoopbackIP reports whether the address belongs to this machine.
func isLoopbackIP(ip net.IP) bool {
	ip = NormalizedIP(ip)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// aclState is the cached allowlist; it is reloaded whenever an admin saves.
type aclState struct {
	Enabled bool
	Rules   []IPRule
	Invalid []string
	Raw     string
	Loaded  time.Time
}

func (s *Server) aclSnapshot() aclState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.acl
}

// ReloadIPAllowlist refreshes the cached rules from the database.
func (s *Server) ReloadIPAllowlist() error {
	raw, err := s.store.Setting(store.SettingIPAllowlist)
	if err != nil {
		return err
	}
	on, err := s.store.Setting(store.SettingIPAllowlistOn)
	if err != nil {
		return err
	}
	rules, invalid := ParseIPRules(raw)
	s.mu.Lock()
	s.acl = aclState{Enabled: on == "1", Rules: rules, Invalid: invalid, Raw: raw, Loaded: time.Now()}
	s.mu.Unlock()
	return nil
}

// SaveIPAllowlist validates and persists the allowlist.
func (s *Server) SaveIPAllowlist(enabled bool, text string) error {
	rules, invalid := ParseIPRules(text)
	if len(invalid) > 0 {
		return fmt.Errorf("mục không hợp lệ: %s", strings.Join(invalid, ", "))
	}
	normalized := make([]string, 0, len(rules))
	for _, r := range rules {
		normalized = append(normalized, r.String())
	}
	raw := strings.Join(normalized, "\n")
	on := "0"
	if enabled {
		on = "1"
	}
	if err := s.store.SetSetting(store.SettingIPAllowlist, raw); err != nil {
		return err
	}
	if err := s.store.SetSetting(store.SettingIPAllowlistOn, on); err != nil {
		return err
	}
	s.mu.Lock()
	s.acl = aclState{Enabled: enabled, Rules: rules, Invalid: nil, Raw: raw, Loaded: time.Now()}
	s.mu.Unlock()
	return nil
}

// IPAllowed reports whether a client address may use the application.
// The local machine is always allowed so an admin cannot lock everyone out.
func (s *Server) IPAllowed(ip net.IP) bool {
	if isLoopbackIP(ip) {
		return true
	}
	acl := s.aclSnapshot()
	if !acl.Enabled || len(acl.Rules) == 0 {
		return true
	}
	return matchRule(acl.Rules, ip) != nil
}

// peerIP extracts the peer address. X-Forwarded-For is deliberately ignored:
// the app talks to clients directly, and trusting the header would let anyone
// bypass the allowlist.
func peerIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return NormalizedIP(net.ParseIP(strings.Trim(host, "[]")))
}

// ipACL blocks requests coming from addresses outside the allowlist. The rules
// are re-read from the database every couple of seconds so that changes made
// with the CLI (the rescue path) apply without restarting the app.
func (s *Server) ipACL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if acl := s.aclSnapshot(); time.Since(acl.Loaded) > 2*time.Second {
			if err := s.ReloadIPAllowlist(); err != nil {
				log.Printf("nạp danh sách IP: %v", err)
			}
		}
		ip := peerIP(r)
		if s.IPAllowed(ip) {
			next.ServeHTTP(w, r)
			return
		}
		log.Printf("IP bị chặn: %s %s (không nằm trong danh sách cho phép)", ip.String(), r.URL.Path)
		denyIP(w, r, ip)
	})
}

func denyIP(w http.ResponseWriter, r *http.Request, ip net.IP) {
	msg := "Địa chỉ IP " + ip.String() + " không nằm trong danh sách được phép."
	if wantsJSON(r) {
		writeJSONStatus(w, http.StatusForbidden, map[string]any{
			"error": msg, "ip": ip.String(), "action": "ip_not_allowed"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, `<!doctype html><html lang="vi"><head><meta charset="utf-8">
<title>IP không được phép</title><link rel="stylesheet" href="/static/style.css"></head>
<body><main class="wrap"><section class="card center-card">
<div class="big-icon">⛔</div><h1>IP không được phép</h1>
<p class="muted">%s</p>
<p class="muted small">Quản trị viên có thể thêm IP/dải mạng này tại trang
<strong>Cài đặt → Danh sách IP được phép</strong> (trên máy chủ), hoặc dùng
<code>congdoan-cli.exe allowlist -add &lt;ip&gt;</code>.</p>
</section></main></body></html>`, template.HTMLEscapeString(msg))
}

// SuggestedCIDR returns the /24 network of a client address, used by the UI to
// propose a convenient allowlist entry.
func SuggestedCIDR(ip net.IP) string {
	ip = NormalizedIP(ip)
	if ip == nil || ip.To4() == nil {
		if ip == nil {
			return ""
		}
		return ip.String() + "/128"
	}
	return (&net.IPNet{IP: ip.Mask(net.CIDRMask(24, 32)), Mask: net.CIDRMask(24, 32)}).String()
}

// SortedRules returns the rules as a displayable, sorted list of strings.
func SortedRules(rules []IPRule) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		out = append(out, r.String())
	}
	sort.Strings(out)
	return out
}
