package web

import "testing"

func TestSameOrigin(t *testing.T) {
	cases := []struct {
		origin, host string
		want         bool
		why          string
	}{
		{"http://127.0.0.1:8080", "127.0.0.1:8080", true, "exact match"},
		{"http://127.0.0.1:8080/", "127.0.0.1:8080", true, "trailing slash"},
		{"HTTP://127.0.0.1:8080", "127.0.0.1:8080", true, "upper-case scheme"},
		{"https://localhost:8080", "localhost:8080", true, "https"},
		{"http://127.0.0.1:8080", "127.0.0.1", true, "proxy dropped the port in Host"},
		{"http://127.0.0.1", "127.0.0.1:8080", true, "proxy dropped the port in Origin"},
		{"http://localhost:8080", "127.0.0.1:8080", true, "loopback aliases"},
		{"http://127.0.0.1:8080", "localhost:8080", true, "loopback aliases (reverse)"},
		{"http://[::1]:8080", "[::1]:8080", true, "IPv6 loopback"},
		{"http://[::1]:8080", "127.0.0.1:8080", true, "IPv6 vs IPv4 loopback"},
		{"null", "127.0.0.1:8080", true, "opaque origin from a local page"},
		{"", "127.0.0.1:8080", true, "missing Origin"},
		{"http://evil.example", "127.0.0.1:8080", false, "cross-site"},
		{"https://evil.example:8080", "127.0.0.1:8080", false, "cross-site with matching port"},
		{"http://127.0.0.1.evil.example", "127.0.0.1:8080", false, "look-alike host"},
		{"http://192.168.1.5:8080", "127.0.0.1:8080", false, "LAN host is not loopback"},
		{"http://evil.example", "localhost:8080", false, "cross-site vs localhost"},
	}
	for _, c := range cases {
		if got := sameOrigin(c.origin, c.host); got != c.want {
			t.Errorf("sameOrigin(%q, %q) = %v, want %v (%s)", c.origin, c.host, got, c.want, c.why)
		}
	}
}

func TestPasswordHashing(t *testing.T) {
	h, err := passwordHashForTest()
	if err != nil {
		t.Fatal(err)
	}
	if !passwordVerifyForTest(h, "Str0ng!Pass") {
		t.Fatal("valid password rejected")
	}
	if passwordVerifyForTest(h, "wrong") {
		t.Fatal("invalid password accepted")
	}
}
