package web

import (
	"net"
	"testing"
)

func TestParseIPRules(t *testing.T) {
	raw := `127.0.0.1
192.168.1.0/24
# máy kế toán
192.168.1.55, 10.0.0.0/8 ; ::1
- 172.16.5.4
not-an-ip
999.1.1.1/24`

	rules, invalid := ParseIPRules(raw)
	if len(rules) != 6 {
		t.Fatalf("got %d rules, want 6: %+v", len(rules), rules)
	}
	if len(invalid) != 2 {
		t.Fatalf("got %d invalid entries, want 2: %v", len(invalid), invalid)
	}
	got := map[string]bool{}
	for _, r := range SortedRules(rules) {
		got[r] = true
	}
	for _, want := range []string{"127.0.0.1", "192.168.1.0/24", "192.168.1.55", "10.0.0.0/8", "::1", "172.16.5.4"} {
		if !got[want] {
			t.Errorf("missing rule %s in %v", want, got)
		}
	}
}

func TestParseIPRulesDedup(t *testing.T) {
	rules, invalid := ParseIPRules("192.168.1.0/24\n192.168.1.1/24\n127.0.0.1\n127.0.0.1")
	if len(invalid) != 0 {
		t.Fatalf("unexpected invalid: %v", invalid)
	}
	if len(rules) != 2 {
		t.Fatalf("expected 2 unique rules, got %d: %+v", len(rules), rules)
	}
}

func TestMatchRule(t *testing.T) {
	rules, _ := ParseIPRules("127.0.0.1\n192.168.1.0/24\n10.0.0.7\n::1\n2001:db8::/32")
	cases := []struct {
		ip   string
		want bool
		why  string
	}{
		{"127.0.0.1", true, "exact ipv4"},
		{"::ffff:127.0.0.1", true, "ipv4-mapped loopback"},
		{"192.168.1.1", true, "inside cidr"},
		{"192.168.1.255", true, "cidr upper bound"},
		{"192.168.2.1", false, "outside cidr"},
		{"10.0.0.7", true, "exact private ip"},
		{"10.0.0.8", false, "neighbour of exact ip"},
		{"::1", true, "ipv6 loopback"},
		{"2001:db8::5", true, "ipv6 cidr"},
		{"2001:db9::5", false, "ipv6 outside cidr"},
		{"8.8.8.8", false, "public"},
	}
	for _, c := range cases {
		ip := NormalizedIP(net.ParseIP(c.ip))
		got := matchRule(rules, ip) != nil
		if got != c.want {
			t.Errorf("match(%s) = %v, want %v (%s)", c.ip, got, c.want, c.why)
		}
	}
}

func TestLoopbackAlwaysAllowed(t *testing.T) {
	if !isLoopbackIP(net.ParseIP("127.0.0.1")) || !isLoopbackIP(net.ParseIP("::1")) {
		t.Fatal("loopback detection broken")
	}
	if isLoopbackIP(net.ParseIP("192.168.1.10")) {
		t.Fatal("LAN address treated as loopback")
	}
}

func TestSuggestedCIDR(t *testing.T) {
	if got := SuggestedCIDR(net.ParseIP("192.168.1.77")); got != "192.168.1.0/24" {
		t.Errorf("SuggestedCIDR = %q, want 192.168.1.0/24", got)
	}
	if got := SuggestedCIDR(net.ParseIP("::1")); got != "::1/128" {
		t.Errorf("SuggestedCIDR(::1) = %q", got)
	}
}
