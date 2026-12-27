package securityutil

import "testing"

func TestParseForwardedHop(t *testing.T) {
	cases := []struct {
		name string
		hop  string
		want string
	}{
		{"IPv4", "192.168.1.100", "192.168.1.100"},
		{"IPv6", "2001:db8::1", "2001:db8::1"},
		{"bracketed IPv6", "[2001:db8::1]", "2001:db8::1"},
		{"IPv6 loopback", "::1", "::1"},
		{"IPv4 with port", "192.168.1.100:8080", "192.168.1.100"},
		{"bracketed IPv6 with port", "[2001:db8::1]:443", "2001:db8::1"},
		{"IPv4-mapped IPv6", "::ffff:203.0.113.9", "203.0.113.9"},
		{"hostname", "example.com", ""},
		{"hostname with port", "example.com:80", ""},
		{"unknown marker", "unknown", ""},
		{"empty", "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseForwardedHop(tc.hop); got != tc.want {
				t.Errorf("parseForwardedHop(%q) = %q, want %q", tc.hop, got, tc.want)
			}
		})
	}
}

func TestForwardedClientIP(t *testing.T) {
	trusted := func(ip string) bool { return ip == "10.0.0.1" || ip == "10.0.0.2" }
	cases := []struct {
		name    string
		values  []string
		want    string
		present bool
	}{
		{"no header", nil, "", false},
		{"only separators", []string{" , "}, "", false},
		{"client claim left of the real hop", []string{"1.2.3.4, 203.0.113.9, 10.0.0.1"}, "203.0.113.9", true},
		{"several header lines read in order", []string{"1.2.3.4", "203.0.113.9:4711", "10.0.0.2"}, "203.0.113.9", true},
		{"unreadable hop stops the walk", []string{"203.0.113.9, unknown, 10.0.0.1"}, "", true},
		{"every hop trusted", []string{"10.0.0.2, 10.0.0.1"}, "10.0.0.2", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, present := ForwardedClientIP(tc.values, trusted)
			if got != tc.want || present != tc.present {
				t.Errorf("ForwardedClientIP(%q) = %q, %v, want %q, %v", tc.values, got, present, tc.want, tc.present)
			}
		})
	}
}
