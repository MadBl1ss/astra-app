package subs

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strelka/internal/confgen"
	"strelka/internal/runx"
	"strelka/internal/xray"
	"strelka/proto"
)

func TestStage3ProtocolsAndRealEngines(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const wgKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

	vmessWS := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{
		"v": "2",
		"ps": "🇩🇪 VMess WS",
		"add": "vm1.example.com",
		"port": "443",
		"id": "`+uuid+`",
		"aid": "0",
		"scy": "auto",
		"net": "ws",
		"type": "none",
		"host": "cdn.example.com",
		"path": "/ws?ed=2048",
		"tls": "tls",
		"fp": "firefox"
	}`))
	vmessHTTP := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{
		"v": 2,
		"ps": "🇳🇱 VMess HTTP",
		"add": "vm2.example.com",
		"port": 80,
		"id": "`+uuid+`",
		"aid": 0,
		"net": "tcp",
		"type": "http",
		"host": "fake.example.com",
		"path": "/api",
		"tls": ""
	}`))
	vmessKCP := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{
		"v": 2,
		"ps": "🇫🇮 VMess KCP",
		"add": "vm3.example.com",
		"port": 443,
		"id": "`+uuid+`",
		"net": "kcp",
		"type": "srtp",
		"path": "kcpseed"
	}`))
	vmessURI := "vmess://" + uuid + "@vm4.example.com:443?encryption=aes-128-gcm&type=grpc&serviceName=svc&security=tls&sni=vm4.example.com#🇸🇪 VMess URI"
	socksB64 := "socks://" + base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t")) + "@sk1.example.com:1080#🇵🇱 Socks B64"
	socks5Auth := "socks5://bob:pass@sk2.example.com:1080#🇫🇷 Socks5 Auth"
	socks5NoAuth := "socks5://sk3.example.com:1080#🇮🇪 Socks5 Open"
	wgLink := "wireguard://" + wgKey + "@wg1.example.com:51820?publickey=" + wgKey + "&presharedkey=" + wgKey + "&address=10.0.0.2,fd00::2/128&reserved=1,2,3&mtu=1280#🇳🇴 WireGuard"
	wgShort := "wg://" + wgKey + "@wg2.example.com:51820?pub=" + wgKey + "&ip=172.16.0.2/32&reserved=AQID#🇩🇰 WG Short"
	tuicLink := "tuic://" + uuid + ":tuicpw@tuic.example.com:443?congestion_control=bbr&alpn=h3&sni=tuic.example.com&udp_relay_mode=native&allow_insecure=1#🇨🇭 TUIC"
	anytlsLink := "anytls://secret:pass@any.example.com:443?sni=any.example.com&fp=chrome&alpn=h2,http/1.1&insecure=1#🇦🇹 AnyTLS"
	// Stage 1 audit fix: Trojan password with colon + multi-host H2.
	trojanColon := "trojan://user:pass@tr.example.com:443?type=h2&host=a.example.com,b.example.com&path=%2Fh2&alpn=h2,%20http/1.1#🇧🇪 Trojan Colon"

	links := []string{
		vmessWS, vmessHTTP, vmessKCP, vmessURI,
		socksB64, socks5Auth, socks5NoAuth,
		wgLink, wgShort, tuicLink, anytlsLink, trojanColon,
	}

	got, skipped := ParseLinks(links, "p", ReservedTags(), true)
	if len(skipped) != 0 || len(got) != len(links) {
		t.Fatalf("parsed=%d/%d skipped=%+v", len(got), len(links), skipped)
	}
	byID := map[string]Server{}
	for _, s := range got {
		byID[s.ID] = s
	}

	// Check VMess WS (sing-box): host->sni fallback + early data.
	if s := byID["p-DE"]; s.Protocol != "vmess" || s.Via != proto.ViaSingBox ||
		!strings.Contains(string(s.Outbound), `"server_name":"cdn.example.com"`) ||
		!strings.Contains(string(s.Outbound), `"max_early_data":2048`) {
		t.Errorf("vmess ws: %+v outbound=%s", s, s.Outbound)
	}
	// Check VMess HTTP & KCP routed to Xray.
	if s := byID["p-NL"]; s.Protocol != "vmess" || s.Via != proto.ViaXray {
		t.Errorf("vmess http should go to xray: %+v", s)
	}
	if s := byID["p-FI"]; s.Protocol != "vmess" || s.Via != proto.ViaXray {
		t.Errorf("vmess kcp should go to xray: %+v", s)
	}
	// Check VMess URI (gRPC + TLS on sing-box).
	if s := byID["p-SE"]; s.Protocol != "vmess" || s.Via != proto.ViaSingBox ||
		!strings.Contains(string(s.Outbound), `"service_name":"svc"`) {
		t.Errorf("vmess uri: %+v outbound=%s", s, s.Outbound)
	}
	// Check SOCKS5 forms.
	if s := byID["p-PL"]; s.Protocol != "socks" || !strings.Contains(string(s.Outbound), `"username":"alice"`) || !strings.Contains(string(s.Outbound), `"password":"s3cr3t"`) {
		t.Errorf("socks b64: %+v outbound=%s", s, s.Outbound)
	}
	if s := byID["p-FR"]; s.Protocol != "socks" || !strings.Contains(string(s.Outbound), `"username":"bob"`) {
		t.Errorf("socks5 auth: %+v outbound=%s", s, s.Outbound)
	}
	if s := byID["p-IE"]; s.Protocol != "socks" || strings.Contains(string(s.Outbound), `"username"`) {
		t.Errorf("socks5 open: %+v outbound=%s", s, s.Outbound)
	}
	// Check WireGuard CIDR auto-suffix (/32) and reserved bytes.
	if s := byID["p-NO"]; s.Protocol != "wireguard" ||
		!strings.Contains(string(s.Outbound), `"10.0.0.2/32"`) ||
		!strings.Contains(string(s.Outbound), `"reserved":[1,2,3]`) {
		t.Errorf("wireguard: %+v outbound=%s", s, s.Outbound)
	}
	if s := byID["p-DK"]; s.Protocol != "wireguard" || !strings.Contains(string(s.Outbound), `"reserved":[1,2,3]`) {
		t.Errorf("wg short: %+v outbound=%s", s, s.Outbound)
	}
	// Check TUIC & AnyTLS & Trojan colon password.
	if s := byID["p-CH"]; s.Protocol != "tuic" || !strings.Contains(string(s.Outbound), `"congestion_control":"bbr"`) || !strings.Contains(string(s.Outbound), `"insecure":true`) {
		t.Errorf("tuic: %+v outbound=%s", s, s.Outbound)
	}
	if s := byID["p-AT"]; s.Protocol != "anytls" || !strings.Contains(string(s.Outbound), `"password":"secret:pass"`) {
		t.Errorf("anytls: %+v outbound=%s", s, s.Outbound)
	}
	if s := byID["p-BE"]; s.Protocol != "trojan" || !strings.Contains(string(s.Outbound), `"password":"user:pass"`) ||
		!strings.Contains(string(s.Outbound), `"host":["a.example.com","b.example.com"]`) {
		t.Errorf("trojan colon/h2: %+v outbound=%s", s, s.Outbound)
	}

	// Validate ALL generated configs through confgen.BuildProbe AND xray.Build against real engines!
	sbExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "sing-box.exe"))
	xrExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "xray.exe"))

	if _, err := os.Stat(sbExe); err == nil {
		var cgSrvs []confgen.Server
		xport := xray.BasePort
		for _, s := range got {
			cs := confgen.Server{ID: s.ID, Outbound: s.Outbound}
			if s.Via == proto.ViaXray {
				cs.XrayPort = xport
				xport++
			}
			cgSrvs = append(cgSrvs, cs)
		}
		probeRaw, err := confgen.BuildProbe(cgSrvs, "127.0.0.1:9", "check", &confgen.Gate{Port: 10, Password: "check"})
		if err != nil {
			t.Fatalf("confgen.BuildProbe: %v", err)
		}
		if !strings.Contains(string(probeRaw), `"endpoints"`) {
			t.Errorf("BuildProbe should place wireguard under top-level endpoints:\n%s", probeRaw)
		}
		cfg := filepath.Join(t.TempDir(), "probe.json")
		os.WriteFile(cfg, probeRaw, 0o600)
		if out, err := runx.Output(context.Background(), FetchTimeout, sbExe, filepath.Dir(cfg), "check", "-c", cfg, "--disable-color"); err != nil {
			t.Errorf("sing-box check BuildProbe failed: %v\n%s\ncfg=%s", err, out, probeRaw)
		}
	}

	if _, err := os.Stat(xrExe); err == nil {
		var xsrvs []xray.Server
		port := xray.BasePort
		for _, s := range got {
			if s.Via == proto.ViaXray {
				xsrvs = append(xsrvs, xray.Server{Tag: s.ID, Port: port, Outbound: s.Xray, Extra: s.XrayExtra})
				port++
			}
		}
		raw, err := xray.Build(xsrvs)
		if err != nil {
			t.Fatalf("xray.Build: %v", err)
		}
		cfg := filepath.Join(t.TempDir(), "xr.json")
		os.WriteFile(cfg, raw, 0o600)
		if err := xray.Test(context.Background(), xrExe, cfg, filepath.Dir(cfg)); err != nil {
			t.Errorf("xray -test failed: %v\ncfg=%s", err, raw)
		}
	}
}

func TestStage1AuditFixes(t *testing.T) {
	// 1. page.go JSON-quoted "subscriptionUrl": "https://..."
	jsonPage := `<script id="__NEXT_DATA__">{"subscriptionUrl":"https://sub.example.com/json-key"}</script>`
	if got := subFromPage(jsonPage); got != "https://sub.example.com/json-key" {
		t.Errorf("JSON-quoted subscriptionUrl: got %q", got)
	}

	// 2. UnwrapServer preserves server #name when unencoded on outer redirect page.
	wrapped := "https://panel.example.com/redirect?link=happ://add/vless://id@vpn.example.com:443#DE 1"
	if got, ok := UnwrapServer(wrapped); !ok || got != "vless://id@vpn.example.com:443#DE 1" {
		t.Errorf("UnwrapServer outer fragment: got (%q, %v)", got, ok)
	}

	// 3. ParseUserInfo handles floats/scientific notation, decodeTitle handles uppercase BASE64:.
	info := ParseUserInfo("upload=1.5e6; download=500.0; total=1e9; expire=1767225600.0")
	if info == nil || *info.Used != 1500500 || *info.Total != 1000000000 || info.Expire == nil {
		t.Errorf("ParseUserInfo float: %+v", info)
	}
	if title := decodeTitle("BASE64:" + base64.StdEncoding.EncodeToString([]byte("Тест"))); title != "Тест" {
		t.Errorf("decodeTitle uppercase BASE64: got %q", title)
	}

	// 4. isStubLink catches base64 VMess stubs and legacy SS stubs.
	vmessStub := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"0.0.0.0","port":"1","id":"x","ps":"App not supported"}`))
	ssStub := "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pw@0.0.0.0:1")) + "#stub"
	if !isStubLink(vmessStub) || !isStubLink(ssStub) || !isStubLink("vless://id@example.com:1/path#stub") {
		t.Error("isStubLink missed VMess, legacy SS, or path-bearing stub")
	}

	// 5. FetchWithFallback tries backup when primary returns an ISP block HTML page (errNoSubOnPage) or 451.
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><html><body>Доступ ограничен</body></html>`)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "trojan://pw@mirror.example.com:443#Mirror\n")
	}))
	defer backup.Close()
	got, err := FetchWithFallback(context.Background(), primary.Client(), primary.URL, backup.URL, "abcdef0123456789")
	if err != nil || len(got.Links) != 1 || !strings.Contains(got.Links[0], "mirror.example.com") {
		t.Errorf("fallback on block page failed: got=%+v err=%v", got, err)
	}

	// 6. Case-insensitive x-hwid-max-devices-reached: True.
	limitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("x-hwid-max-devices-reached", "True")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer limitSrv.Close()
	if _, err := Fetch(context.Background(), limitSrv.Client(), limitSrv.URL, "abcdef0123456789"); err == nil || !strings.Contains(err.Error(), "лимит устройств") {
		t.Errorf("case-insensitive HWID limit header: %v", err)
	}

	// 7. Non-VPN URLs (e.g. Telegram bot notice) and authless socks5/empty-host vmess
	//    stubs must not short-circuit User-Agent fallback.
	const realVless = "vless://11111111-1111-4111-8111-111111111111@ok.example.com:443?security=tls&sni=ok.example.com#OK\n"
	stubCases := map[string]string{
		"non-vpn notice url": "Use Happ: https://t.me/example_bot\n",
		"socks5 stub":        "socks5://0.0.0.0:1#App not supported\n",
		"vmess empty host":   "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"","port":443,"id":"x","ps":"Notice"}`)) + "\n",
	}
	for label, stubBody := range stubCases {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.UserAgent() == "sing-box" {
				fmt.Fprint(w, stubBody)
				return
			}
			fmt.Fprint(w, realVless)
		}))
		got, err := Fetch(context.Background(), s.Client(), s.URL, "abcdef0123456789")
		s.Close()
		if err != nil || len(got.Links) != 1 || !strings.Contains(got.Links[0], "ok.example.com") {
			t.Errorf("%s: fallback failed: got=%+v err=%v", label, got, err)
		}
	}

	// 8. Shadowrocket base64 VMess URI with obfs=websocket, inner query/fragment, and negative aid.
	const uuid = "11111111-1111-4111-8111-111111111111"
	srVMess := "vmess://" + base64.StdEncoding.EncodeToString([]byte("auto:"+uuid+"@sr.example.com:443?obfs=websocket&path=/sr&obfsParam=cdn.example.com&tls=1&alterId=-5#🇩🇪 Shadowrocket"))
	srvs, skipped := ParseLinks([]string{srVMess}, "sr", ReservedTags(), true)
	if len(srvs) != 1 || len(skipped) != 0 || srvs[0].Name != "🇩🇪 Shadowrocket" ||
		!strings.Contains(string(srvs[0].Outbound), `"type":"ws"`) ||
		!strings.Contains(string(srvs[0].Outbound), `"path":"/sr"`) ||
		strings.Contains(string(srvs[0].Outbound), `"alter_id":-`) {
		t.Fatalf("shadowrocket vmess: srvs=%+v skipped=%+v", srvs, skipped)
	}
	validateServersAgainstRealEngines(t, srvs)
}
