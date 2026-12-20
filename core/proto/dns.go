package proto

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// DNSConfig is the resolved DoH server configuration for sing-box's dns-proxy.
type DNSConfig struct {
	Host string // IP address (without brackets) or domain name
	Port int    // 0 means default HTTPS port (443)
	Path string // "" means default DoH path ("/dns-query")
	IsIP bool   // true when Host is a literal IP (needs no domain_resolver)
}

const maxDNSServerLen = 512

// ParseDNSServer validates a settings.dnsServer value — either a known preset
// name or a custom https:// DoH URL — and returns its sing-box HTTPS transport
// fields.
func ParseDNSServer(raw string) (DNSConfig, bool) {
	switch raw {
	case DNSCloudflare:
		return DNSConfig{Host: "1.1.1.1", IsIP: true}, true
	case DNSGoogle:
		return DNSConfig{Host: "8.8.8.8", IsIP: true}, true
	case DNSQuad9:
		return DNSConfig{Host: "9.9.9.9", IsIP: true}, true
	case DNSAdGuard:
		return DNSConfig{Host: "dns.adguard-dns.com", IsIP: false}, true
	}
	if len(raw) == 0 || len(raw) > maxDNSServerLen {
		return DNSConfig{}, false
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return DNSConfig{}, false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return DNSConfig{}, false
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return DNSConfig{}, false
	}
	host := u.Hostname()
	if host == "" {
		return DNSConfig{}, false
	}
	ip := net.ParseIP(host)
	if ip != nil {
		if ip.IsUnspecified() || ip.IsLoopback() {
			return DNSConfig{}, false
		}
		host = ip.String()
	} else if !validDNSHostname(host) {
		return DNSConfig{}, false
	}

	port := 0
	if ps := u.Port(); ps != "" {
		p, err := strconv.Atoi(ps)
		if err != nil || p < 1 || p > 65535 {
			return DNSConfig{}, false
		}
		if p != 443 {
			port = p
		}
	}

	path := u.EscapedPath()
	if path == "" || path == "/" || path == "/dns-query" {
		path = ""
	} else if !strings.HasPrefix(path, "/") {
		return DNSConfig{}, false
	}

	return DNSConfig{
		Host: host,
		Port: port,
		Path: path,
		IsIP: ip != nil,
	}, true
}

func validDNSHostname(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}
