package proto

import "testing"

func TestParseDNSServer(t *testing.T) {
	good := []struct {
		in   string
		want DNSConfig
	}{
		{DNSCloudflare, DNSConfig{Host: "1.1.1.1", IsIP: true}},
		{DNSGoogle, DNSConfig{Host: "8.8.8.8", IsIP: true}},
		{DNSQuad9, DNSConfig{Host: "9.9.9.9", IsIP: true}},
		{DNSAdGuard, DNSConfig{Host: "dns.adguard-dns.com", IsIP: false}},
		{"https://dns.google/dns-query", DNSConfig{Host: "dns.google", IsIP: false}},
		{"https://dns.quad9.net", DNSConfig{Host: "dns.quad9.net", IsIP: false}},
		{"https://dns.nextdns.io/a1b2c3", DNSConfig{Host: "dns.nextdns.io", Path: "/a1b2c3", IsIP: false}},
		{"https://doh.example.com:8443/custom/query", DNSConfig{Host: "doh.example.com", Port: 8443, Path: "/custom/query", IsIP: false}},
		{"https://doh.example.com:443/dns-query", DNSConfig{Host: "doh.example.com", IsIP: false}},
		{"https://1.1.1.2/dns-query", DNSConfig{Host: "1.1.1.2", IsIP: true}},
		{"https://[2606:4700:4700::1111]/dns-query", DNSConfig{Host: "2606:4700:4700::1111", IsIP: true}},
	}
	for _, tc := range good {
		got, ok := ParseDNSServer(tc.in)
		if !ok || got != tc.want {
			t.Errorf("ParseDNSServer(%q) = (%+v, %v), want (%+v, true)", tc.in, got, ok, tc.want)
		}
	}

	bad := []string{
		"",
		"unknown",
		"http://1.1.1.1/dns-query",
		"tls://dns.google",
		"https://",
		"https://localhost/dns-query",
		"https://127.0.0.1/dns-query",
		"https://127.1/dns-query",
		"https://0177.0.0.1/dns-query",
		"https://0.0.0.0/dns-query",
		"https://[::1]/dns-query",
		"https://[::ffff:127.0.0.1]/dns-query",
		"https://[::ffff:0.0.0.0]/dns-query",
		"https://user:pass@dns.example.com/dns-query",
		"https://dns.example.com/dns-query?foo=1",
		"https://dns.example.com/dns-query?",
		"https://dns.example.com/dns-query#frag",
		"https://dns.example.com/dns-query#",
		"https://dns.example.com\\dns-query",
		"https://dns.example.com:0/dns-query",
		"https://dns.example.com:70000/dns-query",
		"https://bad host/dns-query",
		"https://-bad.example.com/dns-query",
		" https://dns.google/dns-query ",
	}
	for _, in := range bad {
		if got, ok := ParseDNSServer(in); ok {
			t.Errorf("ParseDNSServer(%q) = (%+v, true), want false", in, got)
		}
	}
}
