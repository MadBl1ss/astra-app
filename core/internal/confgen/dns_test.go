package confgen

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strelka/internal/clash"
	"strelka/internal/rules"
	"strelka/internal/testjson"
	"strelka/proto"
)

// Different answers let the real engine tell us which DNS server it chose.
// The Clash API sends the same queries before and after a live mode switch.
const (
	localAnswer = "192.0.2.1"
	proxyAnswer = "192.0.2.2"
)

var dnsCases = []struct{ name, protected, split, global string }{
	{"de.example.com", localAnswer, localAnswer, localAnswer},         // VPN server
	{"files.steamcontent.com", localAnswer, localAnswer, localAnswer}, // direct list
	{"api.discord.com", proxyAnswer, proxyAnswer, proxyAnswer},        // VPN list
	{"youtube.com", proxyAnswer, proxyAnswer, proxyAnswer},            // auto-list
	{"web.example.org", proxyAnswer, localAnswer, proxyAnswer},
	{"web.example.ru", proxyAnswer, localAnswer, proxyAnswer},
	{"nas", localAnswer, localAnswer, proxyAnswer},
	{"printer.local", localAnswer, localAnswer, proxyAnswer},
	{"router.lan", localAnswer, localAnswer, proxyAnswer},
	{"nas.home.arpa", localAnswer, localAnswer, proxyAnswer},
	{"20.1.31.172.in-addr.arpa", localAnswer, localAnswer, proxyAnswer},
	{"20.1.32.172.in-addr.arpa", proxyAnswer, localAnswer, proxyAnswer},
}

// Keep preferred_by looking at the real local transport. Only the answers
// come from the two offline hosts tables, so no DNS request leaves the test.
func withDNSFixtures(t *testing.T, raw []byte) []byte {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	dns := cfg["dns"].(map[string]any)
	for tag, addr := range map[string]string{"dns-direct": localAnswer, "dns-proxy": proxyAnswer} {
		hosts := map[string]string{}
		for _, tc := range dnsCases {
			hosts[tc.name] = addr
		}
		dns["servers"] = append(dns["servers"].([]any), map[string]any{
			"type": "hosts", "tag": "test-" + tag, "predefined": hosts,
		})
	}
	for _, item := range dns["rules"].([]any) {
		rule := item.(map[string]any)
		rule["server"] = "test-" + rule["server"].(string)
	}
	dns["final"] = "test-" + dns["final"].(string)
	out, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func checkDNSAnswers(t *testing.T, ctx context.Context, in Input, mode string) {
	t.Helper()
	for _, tc := range dnsCases {
		want := tc.protected
		if mode == ClashGlobal {
			want = tc.global
		} else if in.SmartDNS == proto.SmartDNSSplit {
			want = tc.split
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+in.Controller+"/dns/query?type=A&name="+tc.name, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+in.Secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := testjson.Get(data, "Answer.0.data"); got != want {
			t.Errorf("%s %s: %s, want %s, got %s", in.SmartDNS, mode, tc.name, want, data)
		}
	}
}

func TestDNSServerPresetsAndCustomDoH(t *testing.T) {
	cases := []struct {
		name     string
		setting  string
		host     string
		port     string
		path     string
		resolver string
	}{
		{"empty_default", "", "1.1.1.1", "", "", ""},
		{"cloudflare", proto.DNSCloudflare, "1.1.1.1", "", "", ""},
		{"google", proto.DNSGoogle, "8.8.8.8", "", "", ""},
		{"quad9", proto.DNSQuad9, "9.9.9.9", "", "", ""},
		{"adguard", proto.DNSAdGuard, "dns.adguard-dns.com", "", "", "dns-bootstrap"},
		{"custom_path", "https://dns.nextdns.io/a1b2c3", "dns.nextdns.io", "", "/a1b2c3", "dns-bootstrap"},
		{"custom_port_and_path", "https://doh.example.com:8443/custom/query", "doh.example.com", "8443", "/custom/query", "dns-bootstrap"},
		{"custom_ip", "https://1.1.1.2/dns-query", "1.1.1.2", "", "", ""},
		{"custom_ipv6", "https://[2606:4700:4700::1111]/dns-query", "2606:4700:4700::1111", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, _ := base(t, false, "t-DE")
			in.DNSServer = tc.setting
			raw, err := Build(in)
			if err != nil {
				t.Fatalf("Build(%q): %v", tc.setting, err)
			}
			srv := testjson.Find(raw, "dns.servers", "tag", "dns-proxy")
			if testjson.Get(srv, "type") != "https" || testjson.Get(srv, "detour") != SelectorTag {
				t.Fatalf("dns-proxy must stay DoH over proxy: %s", srv)
			}
			if got := testjson.Get(srv, "server"); got != tc.host {
				t.Errorf("server = %q, want %q (%s)", got, tc.host, srv)
			}
			if got := testjson.Get(srv, "server_port"); got != tc.port {
				t.Errorf("server_port = %q, want %q (%s)", got, tc.port, srv)
			}
			if got := testjson.Get(srv, "path"); got != tc.path {
				t.Errorf("path = %q, want %q (%s)", got, tc.path, srv)
			}
			if got := testjson.Get(srv, "domain_resolver"); got != tc.resolver {
				t.Errorf("domain_resolver = %q, want %q (%s)", got, tc.resolver, srv)
			}
			boot := testjson.Find(raw, "dns.servers", "tag", "dns-bootstrap")
			if tc.resolver == "dns-bootstrap" {
				if testjson.Get(boot, "type") != "https" || testjson.Get(boot, "detour") != SelectorTag || testjson.Get(boot, "server") != "1.1.1.1" {
					t.Errorf("dns-bootstrap must be IP DoH over proxy: %s", boot)
				}
			} else if len(boot) > 0 {
				t.Errorf("unexpected dns-bootstrap for IP-based DoH: %s", boot)
			}
		})
	}
}

// Verifies every preset and custom DoH variant (including domain host, custom
// port, custom path, IPv6, and both Split and Protected Smart DNS policies)
// against the real sing-box binary.
func TestDNSServerConfigsPassEngineCheck(t *testing.T) {
	box := exe(enginesDir(t), "sing-box")
	if _, err := os.Stat(box); err != nil {
		t.Skipf("нет %s: проверка движком пропущена", box)
	}
	variants := []string{
		proto.DNSCloudflare,
		proto.DNSGoogle,
		proto.DNSQuad9,
		proto.DNSAdGuard,
		"https://dns.google/dns-query",
		"https://dns.quad9.net/dns-query",
		"https://dns.nextdns.io/a1b2c3",
		"https://doh.example.com:8443/custom/query",
		"https://1.1.1.2/dns-query",
		"https://[2606:4700:4700::1111]/dns-query",
	}
	policies := []string{proto.SmartDNSSplit, proto.SmartDNSProtected}

	data := t.TempDir()
	rulesDir := filepath.Join(data, "rules")
	if _, err := rules.Ensure(rulesDir); err != nil {
		t.Fatal(err)
	}
	if err := WriteAutoLists(rulesDir); err != nil {
		t.Fatal(err)
	}

	for _, dnsServer := range variants {
		for _, policy := range policies {
			in, _ := base(t, false, "t-DE")
			in.DNSServer = dnsServer
			in.SmartDNS = policy
			raw, err := Build(in)
			if err != nil {
				t.Fatalf("Build(%s, %s): %v", dnsServer, policy, err)
			}
			cfg := filepath.Join(data, "config.json")
			if err := os.WriteFile(cfg, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Check(context.Background(), box, cfg, data); err != nil {
				t.Errorf("sing-box check(%s, %s): %v\n%s", dnsServer, policy, err, raw)
			}
		}
	}
}

// Live no-TUN check with a domain-based custom DoH (custom port + path),
// Protected Smart DNS (dns.final = dns-proxy), and a WireGuard endpoint
// (which requires an IP address for outbound connections). Confirms sing-box
// resolves the DoH host via dns-bootstrap without hitting local DNS or a
// DNS query loopback.
func TestDomainDoHLiveResolvesWithoutLoopback(t *testing.T) {
	box := exe(enginesDir(t), "sing-box")
	if _, err := os.Stat(box); err != nil {
		t.Skipf("нет %s: живая проверка пропущена", box)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	apiAddr := ln.Addr().String()
	ln.Close()

	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxyPort := ln2.Addr().(*net.TCPAddr).Port
	ln2.Close()

	const wgKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	wgRaw := json.RawMessage(`{"type":"wireguard","tag":"wg-NO","address":["10.0.0.2/32"],"private_key":"` + wgKey + `","peers":[{"address":"198.51.100.1","port":51820,"public_key":"` + wgKey + `","allowed_ips":["0.0.0.0/0"]}]}`)

	raw, err := Build(Input{
		Servers:        []Server{{ID: "wg-NO", Outbound: wgRaw}},
		Selected:       "wg-NO",
		Mode:           proto.ModeRule,
		IPv6:           proto.IPv6Block,
		SmartDNS:       proto.SmartDNSProtected,
		DNSServer:      "https://doh.example.test:8443/custom-query",
		LocalProxyPort: proxyPort,
		NoTUN:          true,
		Controller:     apiAddr,
		Secret:         "testsec",
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Replace dns-bootstrap with an offline hosts resolver (and give dns-direct
	// an empty hosts map) so no query leaves the test machine and we prove the
	// DoH host is resolved strictly via dns-bootstrap, not dns-direct.
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["log"] = map[string]any{"level": "debug"}
	dns := cfg["dns"].(map[string]any)
	for i, item := range dns["servers"].([]any) {
		srv := item.(map[string]any)
		switch srv["tag"] {
		case "dns-bootstrap":
			dns["servers"].([]any)[i] = map[string]any{
				"type":       "hosts",
				"tag":        "dns-bootstrap",
				"predefined": map[string]string{"doh.example.test": "192.0.2.53"},
			}
		case "dns-direct":
			dns["servers"].([]any)[i] = map[string]any{
				"type": "hosts",
				"tag":  "dns-direct",
			}
		}
	}
	// Remove preferred_by rule that expects a real local transport.
	var kept []any
	for _, item := range dns["rules"].([]any) {
		r := item.(map[string]any)
		if _, has := r["preferred_by"]; has {
			continue
		}
		kept = append(kept, r)
	}
	dns["rules"] = kept
	raw, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	rulesDir := filepath.Join(dir, "rules")
	if _, err := rules.Ensure(rulesDir); err != nil {
		t.Fatal(err)
	}
	if err := WriteAutoLists(rulesDir); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, box, "run", "-c", cfgPath, "-D", dir, "--disable-color")
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sing-box: %v", err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	t.Cleanup(stop)

	api := clash.New(apiAddr, "testsec")
	t.Cleanup(api.Close)
	ready := false
	for i := 0; i < 40; i++ {
		if _, err := api.Version(ctx); err == nil {
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		stop()
		t.Fatalf("sing-box did not answer Clash API:\n%s", stderr.String())
	}

	// Trigger a DNS query through dns-proxy; the unreachable TEST-NET peer will
	// time out, which is expected — what matters is how doh.example.test was
	// resolved before dialing.
	qctx, qcancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer qcancel()
	req, _ := http.NewRequestWithContext(qctx, http.MethodGet, "http://"+apiAddr+"/dns/query?type=A&name=example.com", nil)
	req.Header.Set("Authorization", "Bearer testsec")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
	stop()

	logs := stderr.String()
	if strings.Contains(strings.ToLower(logs), "loopback") {
		t.Fatalf("DNS loopback detected:\n%s", logs)
	}
	if !strings.Contains(logs, "lookup succeed for doh.example.test: 192.0.2.53") {
		t.Fatalf("expected doh.example.test to resolve via dns-bootstrap to 192.0.2.53:\n%s", logs)
	}
	if !strings.Contains(logs, "outbound connection to 192.0.2.53:8443") {
		t.Fatalf("expected WireGuard outbound dial to 192.0.2.53:8443:\n%s", logs)
	}
}
