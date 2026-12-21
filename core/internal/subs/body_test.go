package subs

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

func TestStage4XrayJSONWithFragmentAndRealEngine(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	// Array of two Xray configs (INCY/Happ format), BOTH using dialerProxy: "fragment"
	// with the same original tag "fragment" — their auxiliary tags must be prefixed
	// uniquely per server so xray.Build never collides!
	xrayArray := `[
	  {
	    "remarks": "🇩🇪 Germany Frag",
	    "outbounds": [
	      {
	        "tag": "proxy",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "de.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none", "flow": "xtls-rprx-vision"}]}]},
	        "streamSettings": {
	          "network": "raw",
	          "security": "reality",
	          "realitySettings": {"serverName": "www.example.com", "fingerprint": "chrome", "publicKey": "` + pbk + `", "shortId": "ab12"},
	          "sockopt": {"dialerProxy": "fragment"}
	        }
	      },
	      {
	        "tag": "fragment",
	        "protocol": "freedom",
	        "settings": {"fragment": {"packets": "tlshello", "length": "10-20", "interval": "10-20"}}
	      },
	      {"tag": "direct", "protocol": "freedom"},
	      {"tag": "block", "protocol": "blackhole"}
	    ]
	  },
	  {
	    "remarks": "🇳🇱 Netherlands Frag",
	    "outbounds": [
	      {
	        "tag": "proxy",
	        "protocol": "trojan",
	        "settings": {"servers": [{"address": "nl.example.com", "port": 443, "password": "secret"}]},
	        "streamSettings": {
	          "network": "ws",
	          "security": "tls",
	          "tlsSettings": {"serverName": "nl.example.com", "fingerprint": "firefox"},
	          "wsSettings": {"path": "/ws", "host": "nl.example.com"},
	          "sockopt": {"dialerProxy": "fragment"}
	        }
	      },
	      {
	        "tag": "fragment",
	        "protocol": "freedom",
	        "settings": {"fragment": {"packets": "tlshello", "length": "5-15", "interval": "5-10"}}
	      }
	    ]
	  }
	]`

	if f, _ := DetectBodyFormat(xrayArray); f != FormatXrayJSON {
		t.Fatalf("DetectBodyFormat(xrayArray) = %q, want %q", f, FormatXrayJSON)
	}
	// Also works when base64-encoded!
	b64Body := base64.StdEncoding.EncodeToString([]byte(xrayArray))
	if f, _ := DetectBodyFormat(b64Body); f != FormatXrayJSON {
		t.Fatalf("DetectBodyFormat(base64(xrayArray)) = %q, want %q", f, FormatXrayJSON)
	}

	srvs, skipped := ParseBody(xrayArray, "inc", ReservedTags(), true)
	if len(skipped) != 0 || len(srvs) != 2 {
		t.Fatalf("parsed=%d skipped=%+v", len(srvs), skipped)
	}

	byID := map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
		if s.Via != proto.ViaXray || len(s.XrayExtra) != 1 {
			t.Errorf("%s: via=%s extra=%d", s.ID, s.Via, len(s.XrayExtra))
		}
		wantAuxTag := s.ID + "__aux_fragment"
		if !strings.Contains(string(s.Xray), `"dialerProxy":"`+wantAuxTag+`"`) {
			t.Errorf("%s: dialerProxy not rewritten to %q: %s", s.ID, wantAuxTag, s.Xray)
		}
		if !strings.Contains(string(s.XrayExtra[0]), `"tag":"`+wantAuxTag+`"`) {
			t.Errorf("%s: aux outbound tag not rewritten to %q: %s", s.ID, wantAuxTag, s.XrayExtra[0])
		}
	}
	if byID["inc-DE"].Name != "🇩🇪 Germany Frag" || byID["inc-NL"].Name != "🇳🇱 Netherlands Frag" {
		t.Errorf("unexpected names: DE=%q NL=%q", byID["inc-DE"].Name, byID["inc-NL"].Name)
	}

	// Validate combined xray.json with real xray.exe run -test!
	xrExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "xray.exe"))
	if _, err := os.Stat(xrExe); err == nil {
		var xsrvs []xray.Server
		for i, s := range srvs {
			xsrvs = append(xsrvs, xray.Server{Tag: s.ID, Port: xray.BasePort + i, Outbound: s.Xray, Extra: s.XrayExtra})
		}
		raw, err := xray.Build(xsrvs)
		if err != nil {
			t.Fatal(err)
		}
		cfg := filepath.Join(t.TempDir(), "xr-frag.json")
		os.WriteFile(cfg, raw, 0o600)
		if err := xray.Test(context.Background(), xrExe, cfg, filepath.Dir(cfg)); err != nil {
			t.Errorf("xray -test on fragment+dialerProxy failed: %v\ncfg=%s", err, raw)
		}
	}
}

func TestStage4SingBoxJSONAndRealEngines(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const wgKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

	// Remnawave-style sing-box config with selector/direct/block, foreign
	// domain_resolver & deprecated domain_strategy & detour, a REALITY server
	// (upgraded to Xray when useXray=true), a legacy WireGuard outbound
	// (auto-converted to 1.14 endpoint), and a Hysteria2 server with obfs=none.
	sbJSON := `{
	  "outbounds": [
	    {"type": "selector", "tag": "proxy", "outbounds": ["🇩🇪 DE Reality", "🇳🇱 NL Hy2", "🇫🇮 FI WG"]},
	    {"type": "direct", "tag": "direct"},
	    {"type": "block", "tag": "block"},
	    {
	      "type": "vless",
	      "tag": "🇩🇪 DE Reality",
	      "server": "de.example.com",
	      "server_port": 443,
	      "uuid": "` + uuid + `",
	      "flow": "xtls-rprx-vision",
	      "detour": "direct",
	      "domain_resolver": "dns-remote",
	      "domain_strategy": "ipv4_only",
	      "tls": {
	        "enabled": true,
	        "server_name": "www.example.com",
	        "utls": {"enabled": true, "fingerprint": "chrome"},
	        "reality": {"enabled": true, "public_key": "` + pbk + `", "short_id": "ab12"}
	      }
	    },
	    {
	      "type": "hysteria2",
	      "tag": "🇳🇱 NL Hy2",
	      "server": "nl.example.com",
	      "server_port": 443,
	      "password": "pw",
	      "domain_strategy": "prefer_ipv4",
	      "obfs": {"type": "none"},
	      "tls": {"enabled": true, "server_name": "nl.example.com"}
	    },
	    {
	      "type": "wireguard",
	      "tag": "🇫🇮 FI WG",
	      "local_address": ["10.0.0.2/32"],
	      "private_key": "` + wgKey + `",
	      "server": "fi.example.com",
	      "server_port": 51820,
	      "peer_public_key": "` + wgKey + `",
	      "reserved": [1, 2, 3],
	      "mtu": 1280
	    }
	  ]
	}`

	if f, _ := DetectBodyFormat(sbJSON); f != FormatSingBoxJSON {
		t.Fatalf("DetectBodyFormat(sbJSON) = %q, want %q", f, FormatSingBoxJSON)
	}

	srvs, skipped := ParseBody(sbJSON, "rm", ReservedTags(), true)
	if len(skipped) != 0 || len(srvs) != 3 {
		t.Fatalf("parsed=%d skipped=%+v", len(srvs), skipped)
	}

	byID := map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
	}
	// REALITY upgraded to Xray when useXray=true.
	if byID["rm-DE"].Via != proto.ViaXray {
		t.Errorf("sing-box REALITY should upgrade to Xray when useXray=true: %+v", byID["rm-DE"])
	}
	// Foreign domain_strategy / obfs=none stripped from Hy2.
	if s := byID["rm-NL"]; s.Via != proto.ViaSingBox ||
		strings.Contains(string(s.Outbound), "domain_strategy") ||
		strings.Contains(string(s.Outbound), `"obfs"`) {
		t.Errorf("nl hy2 cleanup failed: %s", s.Outbound)
	}
	// Legacy WireGuard outbound converted to modern 1.14 endpoint.
	if s := byID["rm-FI"]; s.Protocol != "wireguard" ||
		strings.Contains(string(s.Outbound), "local_address") ||
		!strings.Contains(string(s.Outbound), `"peers"`) {
		t.Errorf("legacy wireguard conversion failed: %s", s.Outbound)
	}

	validateServersAgainstRealEngines(t, srvs)
}

func TestStage4ClashYAMLAndRealEngines(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const wgKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

	clashYAML := `
mixed-port: 7890
proxies:
  - name: "🇩🇪 VLESS Reality"
    type: vless
    server: de.example.com
    port: 443
    uuid: ` + uuid + `
    flow: xtls-rprx-vision
    tls: true
    servername: www.example.com
    client-fingerprint: chrome
    reality-opts:
      public-key: ` + pbk + `
      short-id: ab12
  - name: "🇳🇱 VMess WS"
    type: vmess
    server: nl.example.com
    port: 443
    uuid: ` + uuid + `
    alterId: 0
    cipher: auto
    tls: true
    servername: nl.example.com
    network: ws
    ws-opts:
      path: /ws
      max-early-data: 2048
      headers:
        Host: nl.example.com
  - name: "🇫🇮 Trojan gRPC"
    type: trojan
    server: fi.example.com
    port: 443
    password: secret
    sni: fi.example.com
    skip-cert-verify: true
    network: grpc
    grpc-opts:
      grpc-service-name: mygrpc
  - name: "🇸🇪 SS Obfs"
    type: ss
    server: se.example.com
    port: 8388
    cipher: aes-256-gcm
    password: sspw
    plugin: obfs
    plugin-opts:
      mode: http
      host: obfs.example.com
  - name: "🇵🇱 Hy2 Ports"
    type: hysteria2
    server: pl.example.com
    port: 443
    ports: 20000-30000,8443
    hop-interval: 30
    password: hypw
    up: "100 Mbps"
    down: "200 Mbps"
    obfs: none
    sni: pl.example.com
  - name: "🇨🇭 TUIC"
    type: tuic
    server: ch.example.com
    port: 443
    uuid: ` + uuid + `
    password: tpw
    congestion-controller: bbr
    udp-relay-mode: native
    sni: ch.example.com
    alpn: [h3]
  - name: "🇦🇹 AnyTLS"
    type: anytls
    server: at.example.com
    port: 443
    password: apw
    sni: at.example.com
    client-fingerprint: firefox
  - name: "🇳🇴 WG"
    type: wireguard
    server: no.example.com
    port: 51820
    ip: 10.0.0.2
    private-key: ` + wgKey + `
    public-key: ` + wgKey + `
    pre-shared-key: ` + wgKey + `
    reserved: [1, 2, 3]
    mtu: 1280
  - name: "🇫🇷 Socks5"
    type: socks5
    server: fr.example.com
    port: 1080
    username: u
    password: p
  - name: "Unsupported Snell"
    type: snell
    server: xx.example.com
    port: 443
`

	if f, _ := DetectBodyFormat(clashYAML); f != FormatClashYAML {
		t.Fatalf("DetectBodyFormat(clashYAML) = %q, want %q", f, FormatClashYAML)
	}

	srvs, skipped := ParseBody(clashYAML, "cl", ReservedTags(), true)
	if len(srvs) != 9 || len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "snell") {
		t.Fatalf("parsed=%d (want 9) skipped=%+v", len(srvs), skipped)
	}

	validateServersAgainstRealEngines(t, srvs)
}

func TestFetchAcceptsStructuredConfigWhenNoAgentReturnsURIs(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	xrayBody := `[{
		"remarks": "🇩🇪 Only Xray JSON",
		"outbounds": [
			{
				"tag": "proxy",
				"protocol": "vless",
				"settings": {"vnext": [{"address": "de.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
				"streamSettings": {"network": "raw", "security": "reality", "realitySettings": {"serverName": "a.example.com", "fingerprint": "chrome", "publicKey": "` + pbk + `", "shortId": "ab"}}
			}
		]
	}]`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("profile-title", "Xray Panel")
		fmt.Fprint(w, xrayBody)
	}))
	defer srv.Close()

	got, err := Fetch(context.Background(), srv.Client(), srv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatalf("Fetch Xray JSON failed: %v", err)
	}
	if got.RawBody == "" || got.Title != "Xray Panel" {
		t.Fatalf("expected RawBody and Title, got: %+v", got)
	}
	srvs, skipped := ParseBody(got.RawBody, "p", ReservedTags(), true)
	if len(srvs) != 1 || len(skipped) != 0 || srvs[0].Via != proto.ViaXray {
		t.Fatalf("ParseBody(RawBody): srvs=%+v skipped=%+v", srvs, skipped)
	}
}

func validateServersAgainstRealEngines(t *testing.T, srvs []Server) {
	t.Helper()
	sbExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "sing-box.exe"))
	xrExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "xray.exe"))

	if _, err := os.Stat(sbExe); err == nil {
		var cgSrvs []confgen.Server
		xport := xray.BasePort
		for _, s := range srvs {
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
		cfg := filepath.Join(t.TempDir(), "probe.json")
		os.WriteFile(cfg, probeRaw, 0o600)
		if out, err := runx.Output(context.Background(), FetchTimeout, sbExe, filepath.Dir(cfg), "check", "-c", cfg, "--disable-color"); err != nil {
			t.Errorf("sing-box check failed: %v\n%s\ncfg=%s", err, out, probeRaw)
		}
	}

	if _, err := os.Stat(xrExe); err == nil {
		var xsrvs []xray.Server
		port := xray.BasePort
		for _, s := range srvs {
			if s.Via == proto.ViaXray {
				xsrvs = append(xsrvs, xray.Server{Tag: s.ID, Port: port, Outbound: s.Xray, Extra: s.XrayExtra})
				port++
			}
		}
		if len(xsrvs) > 0 {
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
}

// Verify JSON marshaling of Server with XrayExtra round-trips cleanly.
func TestServerXrayExtraJSONRoundTrip(t *testing.T) {
	orig := Server{
		ID:        "a-DE",
		Protocol:  "vless",
		Via:       proto.ViaXray,
		Xray:      json.RawMessage(`{"tag":"a-DE","protocol":"vless"}`),
		XrayExtra: []json.RawMessage{json.RawMessage(`{"tag":"a-DE__aux_frag","protocol":"freedom"}`)},
	}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var got Server
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.XrayExtra) != 1 || string(got.XrayExtra[0]) != string(orig.XrayExtra[0]) {
		t.Errorf("round-trip XrayExtra: %+v", got.XrayExtra)
	}
}

func TestStage4EdgeCases(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	// Xray 26 realitySettings.password alias instead of publicKey.
	xrPassAlias := `{"remarks":"🇩🇪 X26 Alias","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"x26.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"raw","security":"reality","realitySettings":{"serverName":"a.example.com","fingerprint":"chrome","password":"` + pbk + `","shortId":"ab"}}}]}`
	srvs, skipped := ParseBody(xrPassAlias, "x", ReservedTags(), true)
	if len(srvs) != 1 || len(skipped) != 0 {
		t.Fatalf("xray 26 reality password alias: srvs=%+v skipped=%+v", srvs, skipped)
	}
	validateServersAgainstRealEngines(t, srvs)

	// Clash YAML with leading URL comment, lowercase ws header "host", and v2ray-http-upgrade: true.
	clashEdge := "# Subscription from https://panel.example.com\nproxies: # nodes\n  - name: \"🇳🇱 Upgrade\"\n    type: vless\n    server: up.example.com\n    port: 443\n    uuid: " + uuid + "\n    tls: true\n    servername: up.example.com\n    network: ws\n    ws-opts:\n      path: /up\n      v2ray-http-upgrade: true\n      headers:\n        host: up.example.com\n"
	if f, _ := DetectBodyFormat(clashEdge); f != FormatClashYAML {
		t.Fatalf("clash with leading URL comment: format=%q", f)
	}
	srvs, skipped = ParseBody(clashEdge, "c", ReservedTags(), true)
	if len(srvs) != 1 || len(skipped) != 0 || !strings.Contains(string(srvs[0].Outbound), `"type":"httpupgrade"`) ||
		!strings.Contains(string(srvs[0].Outbound), `"host":"up.example.com"`) {
		t.Fatalf("clash v2ray-http-upgrade: srvs=%+v skipped=%+v outbound=%s", srvs, skipped, srvs[0].Outbound)
	}
	validateServersAgainstRealEngines(t, srvs)

	// Array of full sing-box configs, REALITY with utls.enabled=false (useXray=false),
	// string server_port, dash-separated hy2 server_ports, and unpadded SS-2022 key.
	const wgKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	ss2022Raw := base64.RawURLEncoding.EncodeToString([]byte{251, 255, 254, 253, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	sbArray := `[
	  {
	    "remarks": "🇩🇪 Array Box",
	    "outbounds": [
	      {
	        "type": "vless",
	        "server": "arr1.example.com",
	        "server_port": "443",
	        "uuid": "` + uuid + `",
	        "tls": {
	          "enabled": true,
	          "server_name": "www.example.com",
	          "utls": {"enabled": false, "fingerprint": "chrome"},
	          "reality": {"enabled": true, "public_key": "` + pbk + `", "short_id": "ab12"}
	        }
	      },
	      {
	        "type": "hysteria2",
	        "tag": "🇳🇱 Hy2 Dash",
	        "server": "arr2.example.com",
	        "server_ports": ["20000-30000"],
	        "password": "pw",
	        "tls": {"enabled": true, "server_name": "arr2.example.com"}
	      },
	      {
	        "type": "shadowsocks",
	        "tag": "🇫🇮 SS2022 Raw",
	        "server": "arr3.example.com",
	        "server_port": "8388",
	        "method": "2022-blake3-aes-128-gcm",
	        "password": "` + ss2022Raw + `"
	      }
	    ]
	  },
	  {
	    "endpoints": [
	      {
	        "type": "wireguard",
	        "tag": "🇳🇴 Array WG",
	        "address": ["10.0.0.2/32"],
	        "private_key": "` + wgKey + `",
	        "peers": [{"address": "arr4.example.com", "port": 51820, "public_key": "` + wgKey + `"}]
	      }
	    ]
	  }
	]`
	if f, _ := DetectBodyFormat(sbArray); f != FormatSingBoxJSON {
		t.Fatalf("DetectBodyFormat(sbArray) = %q", f)
	}
	srvs, skipped = ParseBody(sbArray, "sa", ReservedTags(), false)
	if len(srvs) != 4 || len(skipped) != 0 {
		t.Fatalf("sing-box array edge cases: srvs=%d skipped=%+v", len(srvs), skipped)
	}
	validateServersAgainstRealEngines(t, srvs)

	// Xray JSON: string port, circular dialerProxy (a -> b -> a), self-loop,
	// custom fragment outbound named "direct", and Linux sockopt mark/interface stripped.
	xrEdge := `[
	  {
	    "remarks": "🇩🇪 Cycle",
	    "outbounds": [
	      {
	        "tag": "a",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "c1.example.com", "port": "443", "users": [{"id": "` + uuid + `", "encryption": "NONE"}]}]},
	        "streamSettings": {
	          "network": "raw",
	          "security": "tls",
	          "tlsSettings": {"serverName": "c1.example.com", "allowInsecure": true},
	          "sockopt": {"dialerProxy": "b", "mark": 255, "interface": "eth0"}
	        }
	      },
	      {
	        "tag": "b",
	        "protocol": "freedom",
	        "settings": {"fragment": {"packets": "tlshello", "length": "10-20", "interval": "10-20"}},
	        "streamSettings": {"sockopt": {"dialerProxy": "a", "mark": 255}}
	      }
	    ]
	  },
	  {
	    "remarks": "🇳🇱 Custom Direct Frag",
	    "outbounds": [
	      {
	        "tag": "proxy",
	        "protocol": "trojan",
	        "settings": {"servers": [{"address": "c2.example.com", "port": "443", "password": "pw"}]},
	        "streamSettings": {
	          "network": "raw",
	          "security": "tls",
	          "tlsSettings": {"serverName": "c2.example.com"},
	          "sockopt": {"dialerProxy": "direct"}
	        }
	      },
	      {
	        "tag": "direct",
	        "protocol": "freedom",
	        "settings": {"fragment": {"packets": "tlshello", "length": "5-10", "interval": "5-10"}}
	      }
	    ]
	  }
	]`
	srvs, skipped = ParseBody(xrEdge, "xe", ReservedTags(), true)
	if len(srvs) != 2 || len(skipped) != 0 {
		t.Fatalf("xray edge cases: srvs=%d skipped=%+v", len(srvs), skipped)
	}
	byID := map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
	}
	if strings.Contains(string(byID["xe-DE"].Xray), `"mark"`) || strings.Contains(string(byID["xe-DE"].Xray), `"interface"`) {
		t.Errorf("sockopt mark/interface leaked: %s", byID["xe-DE"].Xray)
	}
	if len(byID["xe-DE"].XrayExtra) != 1 || strings.Contains(string(byID["xe-DE"].XrayExtra[0]), `"dialerProxy"`) {
		t.Errorf("circular dialerProxy back-edge not cleared: %s", byID["xe-DE"].XrayExtra)
	}
	if len(byID["xe-NL"].XrayExtra) != 1 || !strings.Contains(string(byID["xe-NL"].Xray), `"dialerProxy":"xe-NL__aux_direct"`) {
		t.Errorf("custom fragment outbound named direct was dropped: %s extra=%s", byID["xe-NL"].Xray, byID["xe-NL"].XrayExtra)
	}
	validateServersAgainstRealEngines(t, srvs)

	// Clash YAML: string xhttp extra, YAML anchors/aliases, integer password & short-id,
	// wireguard peers list without top-level server/port, negative min-idle-session, inline proxies.
	clashHard := `
#profile-title: Clash Hard
x-base: &base
  tls: true
  skip-cert-verify: true
proxies:
  - <<: *base
    name: "🇩🇪 XHTTP StrExtra"
    type: vless
    server: xh.example.com
    port: 443
    uuid: ` + uuid + `
    servername: xh.example.com
    network: xhttp
    xhttp-opts:
      path: /xh
      mode: auto
      extra: '{"xPaddingBytes":"100-200"}'
  - <<: *base
    name: "🇳🇱 IntPass"
    type: trojan
    server: ip.example.com
    port: 443
    password: 12345678
    sni: ip.example.com
    reality-opts:
      public-key: ` + pbk + `
      short-id: 12345678
  - name: "🇫🇮 WG PeersOnly"
    type: wireguard
    ip: 10.0.0.2
    private-key: ` + wgKey + `
    peers:
      - server: wgp.example.com
        port: 51820
        public-key: ` + wgKey + `
        reserved: [4, 5, 6]
  - name: "🇸🇪 AnyTLS NegIdle"
    type: anytls
    server: an.example.com
    port: 443
    password: apw
    sni: an.example.com
    min-idle-session: -3
`
	srvs, skipped = ParseBody(clashHard, "ch", ReservedTags(), true)
	if len(srvs) != 4 || len(skipped) != 0 {
		t.Fatalf("clash hard cases: srvs=%d skipped=%+v", len(srvs), skipped)
	}
	byID = map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
	}
	if !strings.Contains(string(byID["ch-DE"].Xray), `"xPaddingBytes":"100-200"`) {
		t.Errorf("clash string xhttp extra not preserved as object: %s", byID["ch-DE"].Xray)
	}
	if strings.Contains(string(byID["ch-SE"].Outbound), `"min_idle_session":-`) {
		t.Errorf("negative min_idle_session leaked: %s", byID["ch-SE"].Outbound)
	}
	validateServersAgainstRealEngines(t, srvs)

	// Inline Clash YAML flow sequence "proxies: [...]" must be detected.
	inlineClash := `proxies: [{name: "🇩🇪 Inline", type: trojan, server: inl.example.com, port: 443, password: pw, sni: inl.example.com}]`
	if f, _ := DetectBodyFormat(inlineClash); f != FormatClashYAML {
		t.Fatalf("inline clash proxies: format=%q", f)
	}
	if srvs, skipped := ParseBody(inlineClash, "ic", ReservedTags(), true); len(srvs) != 1 || len(skipped) != 0 {
		t.Fatalf("inline clash parse: srvs=%d skipped=%+v", len(srvs), skipped)
	}
}

func TestRound2EngineAndFormatEdgeCases(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const paddedPBK = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	const wgKeyPad = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	const wgKeyNoPad = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const wgKeyHex = "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"
	ss16Bytes := []byte{251, 255, 254, 253, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	ss16RawURL := base64.RawURLEncoding.EncodeToString(ss16Bytes)
	ss16StdPad := base64.StdEncoding.EncodeToString(ss16Bytes)

	// 1. URI + Xray JSON xhttp downloadSettings (allowInsecure, sockopt mark/interface,
	//    padded REALITY key, sendThrough, shared & downloadSettings-only dialerProxy,
	//    and legacy XTLS flow values).
	xhttpURI := "vless://" + uuid + "@xuri.example.com:443?type=xhttp&path=%2F&security=tls&sni=xuri.example.com&extra=" +
		`%7B%22downloadSettings%22%3A%7B%22address%22%3A%22dl.example.com%22%2C%22port%22%3A443%2C%22network%22%3A%22xhttp%22%2C%22security%22%3A%22tls%22%2C%22tlsSettings%22%3A%7B%22serverName%22%3A%22dl.example.com%22%2C%22allowInsecure%22%3Atrue%7D%2C%22sockopt%22%3A%7B%22mark%22%3A100%2C%22interface%22%3A%22eth0%22%7D%7D%7D#%F0%9F%87%A9%F0%9F%87%AA%20XHTTP%20URI`
	xhttpRealityDLURI := "vless://" + uuid + "@xuri2.example.com:443?type=xhttp&path=%2F&security=tls&sni=xuri2.example.com&extra=" +
		`%7B%22downloadSettings%22%3A%7B%22address%22%3A%22dl2.example.com%22%2C%22port%22%3A443%2C%22network%22%3A%22xhttp%22%2C%22security%22%3A%22reality%22%2C%22realitySettings%22%3A%7B%22serverName%22%3A%22dl2.example.com%22%2C%22fingerprint%22%3A%22bogus%22%2C%22publicKey%22%3A%22` + paddedPBK + `%22%2C%22shortId%22%3A%22AB12%22%7D%7D%7D#%F0%9F%87%B3%F0%9F%87%B1%20XHTTP%20RealDL`
	legacyFlowURI := "vless://" + uuid + "@flow.example.com:443?flow=xtls-rprx-direct&security=reality&sni=flow.example.com&pbk=" + pbk + "&sid=ab#%F0%9F%87%AB%F0%9F%87%AE%20LegacyFlow"
	uriSrvs, uriSkipped := ParseLinks([]string{xhttpURI, xhttpRealityDLURI, legacyFlowURI}, "u", ReservedTags(), true)
	if len(uriSrvs) != 3 || len(uriSkipped) != 0 {
		t.Fatalf("round2 URI parse: srvs=%d skipped=%+v", len(uriSrvs), uriSkipped)
	}
	for _, s := range uriSrvs {
		if strings.Contains(string(s.Xray), "allowInsecure") || strings.Contains(string(s.Xray), "xtls-rprx-direct") {
			t.Errorf("%s leaked forbidden field: %s", s.ID, s.Xray)
		}
	}
	validateServersAgainstRealEngines(t, uriSrvs)

	// 2. Xray JSON with JSONC comments + trailing commas + string containing "//" and "/*",
	//    sendThrough, nested downloadSettings.sockopt (mark/interface + shared dialerProxy +
	//    downloadSettings-only dialerProxy + downloadSettings cycle), legacy flow,
	//    valid/normalized SS-2022 and WireGuard, and rejected invalid SS/WG entries.
	xrayJSONC := `// Panel export https://panel.example.com/sub
/* Multi-line
   header comment */
[
  {
    "remarks": "🇩🇪 Shared DL Frag https://keep.example.com // /* literal */ \"ok\"",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "vless",
        "sendThrough": "192.0.2.55",
        "settings": {"vnext": [{"address": "j1.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none", "flow": "xtls-rprx-direct"}]}]},
        "streamSettings": {
          "network": "xhttp",
          "security": "tls",
          "tlsSettings": {"serverName": "j1.example.com", "allowInsecure": true},
          "sockopt": {"dialerProxy": "frag", "mark": 255, "interface": "eth0"},
          "xhttpSettings": {
            "path": "/xh",
            "extra": {
              "downloadSettings": {
                "address": "dl1.example.com",
                "port": 443,
                "network": "xhttp",
                "security": "tls",
                "tlsSettings": {"serverName": "dl1.example.com", "allowInsecure": true},
                "sockopt": {"dialerProxy": "frag", "mark": 255, "interface": "eth0"},
              },
            },
          },
        }, // trailing comma!
      },
      {
        "tag": "frag",
        "protocol": "freedom",
        "sendThrough": "192.0.2.55",
        "settings": {"fragment": {"packets": "tlshello", "length": "10-20", "interval": "10-20"}},
      },
    ]
  },
  {
    "remarks": "🇳🇱 DL-Only Relay & Cycle",
    "outbounds": [
      {
        "tag": "entry",
        "protocol": "vless",
        "settings": {"vnext": [{"address": "j2.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none", "flow": "XTLS-RPRX-VISION"}]}]},
        "streamSettings": {
          "network": "xhttp",
          "security": "tls",
          "tlsSettings": {"serverName": "j2.example.com"},
          "xhttpSettings": {
            "path": "/",
            "extra": {
              "downloadSettings": {
                "address": "dl2.example.com",
                "port": 443,
                "network": "xhttp",
                "security": "tls",
                "tlsSettings": {"serverName": "dl2.example.com"},
                "sockopt": {"dialerProxy": "dlfrag"}
              }
            }
          }
        }
      },
      {
        "tag": "dlfrag",
        "protocol": "freedom",
        "settings": {"fragment": {"packets": "tlshello", "length": "5-15", "interval": "5-10"}},
        "streamSettings": {"sockopt": {"dialerProxy": "entry"}}
      }
    ]
  },
  {
    "remarks": "🇫🇮 Xray SS2022 Unpadded",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "shadowsocks",
        "settings": {"servers": [{"address": "ss22.example.com", "port": 8388, "method": "2022-blake3-aes-128-gcm", "password": "` + ss16RawURL + `"}]}
      }
    ]
  },
  {
    "remarks": "🇸🇪 Xray WG Hex & Unpadded",
    "outbounds": [
      {
        "tag": "proxy",
        "protocol": "wireguard",
        "settings": {
          "secretKey": "` + wgKeyNoPad + `",
          "address": ["10.0.0.2"],
          "peers": [{"publicKey": "` + wgKeyHex + `", "preSharedKey": "` + wgKeyNoPad + `", "endpoint": "wgx.example.com:51820"}]
        }
      }
    ]
  },
  {
    "remarks": "Bad Xray SS Empty PW",
    "outbounds": [{"tag": "proxy", "protocol": "shadowsocks", "settings": {"servers": [{"address": "b1.example.com", "port": 8388, "method": "aes-256-gcm", "password": ""}]}}]
  },
  {
    "remarks": "Bad Xray SS Cipher",
    "outbounds": [{"tag": "proxy", "protocol": "shadowsocks", "settings": {"servers": [{"address": "b2.example.com", "port": 8388, "method": "aes-256-cfb", "password": "pw"}]}}]
  },
  {
    "remarks": "Bad Xray SS2022 Key",
    "outbounds": [{"tag": "proxy", "protocol": "shadowsocks", "settings": {"servers": [{"address": "b3.example.com", "port": 8388, "method": "2022-blake3-aes-128-gcm", "password": "notakey"}]}}]
  },
  {
    "remarks": "Bad Xray WG Secret",
    "outbounds": [{"tag": "proxy", "protocol": "wireguard", "settings": {"secretKey": "bad!", "peers": [{"publicKey": "` + wgKeyPad + `", "endpoint": "b4.example.com:51820"}]}}]
  },
  {
    "remarks": "Bad Xray WG Peer Pub",
    "outbounds": [{"tag": "proxy", "protocol": "wireguard", "settings": {"secretKey": "` + wgKeyPad + `", "peers": [{"publicKey": "bad!", "endpoint": "b5.example.com:51820"}]}}]
  },
  {
    "remarks": "Bad Xray WG PSK",
    "outbounds": [{"tag": "proxy", "protocol": "wireguard", "settings": {"secretKey": "` + wgKeyPad + `", "peers": [{"publicKey": "` + wgKeyPad + `", "preSharedKey": "bad!", "endpoint": "b6.example.com:51820"}]}}]
  }
]`
	if f, _ := DetectBodyFormat(xrayJSONC); f != FormatXrayJSON {
		t.Fatalf("DetectBodyFormat(xrayJSONC) = %q, want %q", f, FormatXrayJSON)
	}
	srvs, skipped := ParseBody(xrayJSONC, "x2", ReservedTags(), true)
	if len(srvs) != 4 {
		t.Fatalf("xrayJSONC parsed=%d (want 4), skipped=%+v", len(srvs), skipped)
	}
	skipTotal := 0
	for _, sk := range skipped {
		skipTotal += sk.Count
	}
	if skipTotal != 6 {
		t.Fatalf("xrayJSONC skipped total=%d (want 6): %+v", skipTotal, skipped)
	}
	byID := map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
	}
	de := byID["x2-DE"]
	if !strings.Contains(de.Name, `https://keep.example.com // /* literal */ "ok"`) {
		t.Errorf("JSONC corrupted string literal in remarks: %q", de.Name)
	}
	if strings.Contains(string(de.Xray), "sendThrough") || strings.Contains(string(de.Xray), `"mark"`) ||
		strings.Contains(string(de.Xray), `"interface"`) || strings.Contains(string(de.Xray), "allowInsecure") ||
		strings.Contains(string(de.Xray), "xtls-rprx-direct") {
		t.Errorf("x2-DE leaked cleaned fields: %s", de.Xray)
	}
	if len(de.XrayExtra) != 1 {
		t.Errorf("x2-DE shared DAG fragment should be emitted once, got %d: %s", len(de.XrayExtra), de.XrayExtra)
	}
	if strings.Count(string(de.Xray), `"dialerProxy":"x2-DE__aux_frag"`) != 2 {
		t.Errorf("x2-DE both top-level and downloadSettings dialerProxy should be rewritten: %s", de.Xray)
	}
	if strings.Contains(string(de.XrayExtra[0]), "sendThrough") {
		t.Errorf("x2-DE aux outbound leaked sendThrough: %s", de.XrayExtra[0])
	}
	nl := byID["x2-NL"]
	if len(nl.XrayExtra) != 1 || !strings.Contains(string(nl.Xray), `"dialerProxy":"x2-NL__aux_dlfrag"`) ||
		strings.Contains(string(nl.XrayExtra[0]), `"dialerProxy"`) {
		t.Errorf("x2-NL downloadSettings dialerProxy / cycle break failed: xray=%s extra=%s", nl.Xray, nl.XrayExtra)
	}
	if !strings.Contains(string(byID["x2-FI"].Xray), `"password":"`+ss16StdPad+`"`) {
		t.Errorf("x2-FI SS-2022 key not normalized to padded std base64: %s", byID["x2-FI"].Xray)
	}
	validateServersAgainstRealEngines(t, srvs)

	// Unterminated block comment must NOT be classified as valid JSON.
	if f, _ := DetectBodyFormat(`/* unterminated {"outbounds":[{"type":"vless"}]}`); f != FormatUnknown {
		t.Errorf("unterminated JSONC comment misclassified as %q", f)
	}

	// 3. sing-box JSONC (plain & base64) with transport type "tcp", "raw", and "h2".
	sbJSONC := `// sing-box config with comments
{
  /* nodes */
  "outbounds": [
    {
      "type": "vless",
      "tag": "🇩🇪 SB TCP Flow",
      "server": "sbt1.example.com",
      "server_port": 443,
      "uuid": "` + uuid + `",
      "flow": "xtls-rprx-vision",
      "transport": {"type": "tcp"},
      "tls": {"enabled": true, "server_name": "sbt1.example.com"},
    },
    {
      "type": "trojan",
      "tag": "🇳🇱 SB Raw",
      "server": "sbt2.example.com",
      "server_port": 443,
      "password": "pw",
      "transport": {"type": "raw"},
      "tls": {"enabled": true, "server_name": "sbt2.example.com"},
    },
    {
      "type": "vless",
      "tag": "🇫🇮 SB H2",
      "server": "sbt3.example.com",
      "server_port": 443,
      "uuid": "` + uuid + `",
      "transport": {"type": "h2", "path": "/h2"},
      "tls": {"enabled": true, "server_name": "sbt3.example.com"},
    },
  ]
}`
	if f, _ := DetectBodyFormat(sbJSONC); f != FormatSingBoxJSON {
		t.Fatalf("DetectBodyFormat(sbJSONC) = %q, want %q", f, FormatSingBoxJSON)
	}
	if f, _ := DetectBodyFormat(base64.StdEncoding.EncodeToString([]byte(sbJSONC))); f != FormatSingBoxJSON {
		t.Fatalf("DetectBodyFormat(b64(sbJSONC)) = %q, want %q", f, FormatSingBoxJSON)
	}
	sbSrvs, sbSkipped := ParseBody(sbJSONC, "sb2", ReservedTags(), false)
	if len(sbSrvs) != 3 || len(sbSkipped) != 0 {
		t.Fatalf("sbJSONC: srvs=%d skipped=%+v", len(sbSrvs), sbSkipped)
	}
	sbByID := map[string]Server{}
	for _, s := range sbSrvs {
		sbByID[s.ID] = s
	}
	if strings.Contains(string(sbByID["sb2-DE"].Outbound), `"transport"`) ||
		!strings.Contains(string(sbByID["sb2-DE"].Outbound), `"flow":"xtls-rprx-vision"`) {
		t.Errorf("sb2-DE should strip tcp transport and keep vision flow: %s", sbByID["sb2-DE"].Outbound)
	}
	if strings.Contains(string(sbByID["sb2-NL"].Outbound), `"transport"`) {
		t.Errorf("sb2-NL should strip raw transport: %s", sbByID["sb2-NL"].Outbound)
	}
	if !strings.Contains(string(sbByID["sb2-FI"].Outbound), `"type":"http"`) {
		t.Errorf("sb2-FI should map h2 transport to http: %s", sbByID["sb2-FI"].Outbound)
	}
	validateServersAgainstRealEngines(t, sbSrvs)

	// 4. Clash / Mihomo YAML edge cases:
	//    - cert pin "fingerprint" must NOT become uTLS "chrome",
	//    - empty "reality-opts: {}" must NOT override "tls: true",
	//    - hysteria2 YAML list "ports: [20000-30000, 443]",
	//    - clashVMess xhttp-opts (with downloadSettings.allowInsecure) & kcp-opts,
	//    - gRPC mode=multi & authority on VLESS and VMess.
	clashEdge2 := `
proxies:
  - name: "🇩🇪 VLESS CertPin EmptyReal"
    type: vless
    server: c1.example.com
    port: 443
    uuid: ` + uuid + `
    tls: true
    servername: c1.example.com
    fingerprint: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    reality-opts: {}
  - name: "🇳🇱 VMess CertPin EmptyReal"
    type: vmess
    server: c2.example.com
    port: 443
    uuid: ` + uuid + `
    alterId: 0
    cipher: auto
    tls: true
    servername: c2.example.com
    fingerprint: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
    reality-opts: {}
  - name: "🇫🇮 Hy2 PortsList"
    type: hysteria2
    server: c3.example.com
    port: 443
    ports:
      - "20000-30000"
      - 443
    password: hypw
    sni: c3.example.com
    fingerprint: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
  - name: "🇸🇪 VMess XHTTP DL"
    type: vmess
    server: c4.example.com
    port: 443
    uuid: ` + uuid + `
    tls: true
    servername: c4.example.com
    network: xhttp
    xhttp-opts:
      path: /vmxh
      mode: packet-up
      extra:
        downloadSettings:
          address: dl.example.com
          port: 443
          network: xhttp
          security: tls
          tlsSettings:
            serverName: dl.example.com
            allowInsecure: true
  - name: "🇵🇱 VMess KCP"
    type: vmess
    server: c5.example.com
    port: 443
    uuid: ` + uuid + `
    network: kcp
    kcp-opts:
      seed: myseed
      header-type: dtls
  - name: "🇨🇭 VLESS gRPC MultiAuth"
    type: vless
    server: c6.example.com
    port: 443
    uuid: ` + uuid + `
    servername: c6.example.com
    network: grpc
    grpc-opts:
      grpc-service-name: vsvc
      grpc-mode: multi
      authority: vauth.example.com
    reality-opts:
      public-key: ` + pbk + `
      short-id: ab12
  - name: "🇦🇹 VMess gRPC MultiAuth"
    type: vmess
    server: c7.example.com
    port: 443
    uuid: ` + uuid + `
    servername: c7.example.com
    network: grpc
    grpc-opts:
      grpc-service-name: msvc
      mode: multi
      authority: mauth.example.com
    reality-opts:
      public-key: ` + pbk + `
      short-id: ab12
  - name: "🇳🇴 AnyTLS CertPin"
    type: anytls
    server: c8.example.com
    port: 443
    password: apw
    sni: c8.example.com
    fingerprint: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
`
	clSrvs, clSkipped := ParseBody(clashEdge2, "cl2", ReservedTags(), true)
	if len(clSrvs) != 8 || len(clSkipped) != 0 {
		t.Fatalf("clashEdge2: srvs=%d (want 8) skipped=%+v", len(clSrvs), clSkipped)
	}
	clByID := map[string]Server{}
	for _, s := range clSrvs {
		clByID[s.ID] = s
	}
	for _, id := range []string{"cl2-DE", "cl2-NL", "cl2-FI", "cl2-NO"} {
		if strings.Contains(string(clByID[id].Outbound), `"utls"`) {
			t.Errorf("%s turned cert pin fingerprint into uTLS: %s", id, clByID[id].Outbound)
		}
	}
	if !strings.Contains(string(clByID["cl2-FI"].Outbound), `"20000:30000"`) ||
		!strings.Contains(string(clByID["cl2-FI"].Outbound), `"443:443"`) {
		t.Errorf("cl2-FI ports list not parsed: %s", clByID["cl2-FI"].Outbound)
	}
	if clByID["cl2-SE"].Via != proto.ViaXray || strings.Contains(string(clByID["cl2-SE"].Xray), "allowInsecure") ||
		!strings.Contains(string(clByID["cl2-SE"].Xray), `"path":"/vmxh"`) {
		t.Errorf("cl2-SE vmess xhttp: %s", clByID["cl2-SE"].Xray)
	}
	if clByID["cl2-PL"].Via != proto.ViaXray || !strings.Contains(string(clByID["cl2-PL"].Xray), `"seed":"myseed"`) ||
		!strings.Contains(string(clByID["cl2-PL"].Xray), `"type":"dtls"`) {
		t.Errorf("cl2-PL vmess kcp: %s", clByID["cl2-PL"].Xray)
	}
	if !strings.Contains(string(clByID["cl2-CH"].Xray), `"multiMode":true`) ||
		!strings.Contains(string(clByID["cl2-CH"].Xray), `"authority":"vauth.example.com"`) {
		t.Errorf("cl2-CH vless grpc mode/authority: %s", clByID["cl2-CH"].Xray)
	}
	if !strings.Contains(string(clByID["cl2-AT"].Xray), `"multiMode":true`) ||
		!strings.Contains(string(clByID["cl2-AT"].Xray), `"authority":"mauth.example.com"`) {
		t.Errorf("cl2-AT vmess grpc mode/authority: %s", clByID["cl2-AT"].Xray)
	}
	validateServersAgainstRealEngines(t, clSrvs)

	// 5. VMess edge cases: V2RayN JSON gRPC type=multi -> multiMode=true,
	//    Shadowrocket obfs=grpc, obfs=h2, and skip-cert-verify=1.
	vmGRPCMulti := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{
		"v": "2",
		"ps": "🇩🇪 VMess gRPC Multi",
		"add": "vmg.example.com",
		"port": 443,
		"id": "`+uuid+`",
		"net": "grpc",
		"type": "multi",
		"path": "gsvc",
		"tls": "reality",
		"sni": "vmg.example.com",
		"pbk": "`+pbk+`",
		"sid": "ab12"
	}`))
	srGRPC := "vmess://" + base64.StdEncoding.EncodeToString([]byte("auto:"+uuid+"@srg.example.com:443?obfs=grpc&path=mygrpc&tls=1&skip-cert-verify=1#🇳🇱 SR gRPC"))
	srH2 := "vmess://" + base64.StdEncoding.EncodeToString([]byte("auto:"+uuid+"@srh2.example.com:443?obfs=h2&path=/h2path&obfsParam=cdn.example.com&tls=1&skip-cert-verify=1#🇫🇮 SR H2"))
	vmSrvs, vmSkipped := ParseLinks([]string{vmGRPCMulti, srGRPC, srH2}, "vm2", ReservedTags(), true)
	if len(vmSrvs) != 3 || len(vmSkipped) != 0 {
		t.Fatalf("vmess edge cases: srvs=%d skipped=%+v", len(vmSrvs), vmSkipped)
	}
	vmByID := map[string]Server{}
	for _, s := range vmSrvs {
		vmByID[s.ID] = s
	}
	if vmByID["vm2-DE"].Via != proto.ViaXray || !strings.Contains(string(vmByID["vm2-DE"].Xray), `"multiMode":true`) {
		t.Errorf("vm2-DE v2rayn grpc type=multi not mapped: %s", vmByID["vm2-DE"].Xray)
	}
	if !strings.Contains(string(vmByID["vm2-NL"].Outbound), `"type":"grpc"`) ||
		!strings.Contains(string(vmByID["vm2-NL"].Outbound), `"service_name":"mygrpc"`) ||
		!strings.Contains(string(vmByID["vm2-NL"].Outbound), `"insecure":true`) {
		t.Errorf("vm2-NL shadowrocket obfs=grpc + skip-cert-verify: %s", vmByID["vm2-NL"].Outbound)
	}
	if !strings.Contains(string(vmByID["vm2-FI"].Outbound), `"type":"http"`) ||
		!strings.Contains(string(vmByID["vm2-FI"].Outbound), `"path":"/h2path"`) ||
		!strings.Contains(string(vmByID["vm2-FI"].Outbound), `"insecure":true`) {
		t.Errorf("vm2-FI shadowrocket obfs=h2 + skip-cert-verify: %s", vmByID["vm2-FI"].Outbound)
	}
	validateServersAgainstRealEngines(t, vmSrvs)
}

func TestRound3ReviewFixesAndLiveEngines(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const paddedPBK = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	const wgKeyPad = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	ss16Bytes := []byte{251, 255, 254, 253, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	ss16RawURL := base64.RawURLEncoding.EncodeToString(ss16Bytes)
	ss16StdPad := base64.StdEncoding.EncodeToString(ss16Bytes)

	// 1. Multi-hop Xray dialerProxy DAG (entry -> relay1 -> relay2 -> frag, where
	//    relay1 is shared by top-level sockopt and downloadSettings.sockopt,
	//    downloadSettings has string port "443", relay1 has unpadded SS-2022 key,
	//    and relay2 has padded REALITY publicKey + unknown fingerprint),
	//    plus a server with a broken auxiliary relay (must be rejected in pre-check),
	//    plus Xray WireGuard reserved normalization/rejection, bad 2nd peer endpoint,
	//    and Xray SS-2022 ChaCha20 multi-key rejection, plus bare array item remarks.
	xrayMulti := `[
	  {
	    "remarks": "🇩🇪 MultiHop DAG",
	    "outbounds": [
	      {
	        "tag": "entry",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "entry.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
	        "streamSettings": {
	          "network": "xhttp",
	          "security": "tls",
	          "tlsSettings": {"serverName": "entry.example.com"},
	          "sockopt": {"dialerProxy": "relay1"},
	          "xhttpSettings": {
	            "path": "/xh",
	            "extra": {
	              "downloadSettings": {
	                "address": "dl.example.com",
	                "port": "443",
	                "network": "xhttp",
	                "security": "tls",
	                "tlsSettings": {"serverName": "dl.example.com"},
	                "sockopt": {"dialerProxy": "relay1"}
	              }
	            }
	          }
	        }
	      },
	      {
	        "tag": "relay1",
	        "protocol": "shadowsocks",
	        "settings": {"servers": [{"address": "r1.example.com", "port": 8388, "method": "2022-blake3-aes-128-gcm", "password": "` + ss16RawURL + `"}]},
	        "streamSettings": {"sockopt": {"dialerProxy": "relay2"}}
	      },
	      {
	        "tag": "relay2",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "r2.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
	        "streamSettings": {
	          "network": "raw",
	          "security": "reality",
	          "realitySettings": {"serverName": "r2.example.com", "fingerprint": "custom_fp", "publicKey": "` + paddedPBK + `", "shortId": "AB12"},
	          "sockopt": {"dialerProxy": "frag"}
	        }
	      },
	      {
	        "tag": "frag",
	        "protocol": "freedom",
	        "settings": {"fragment": {"packets": "tlshello", "length": "10-20", "interval": "10-20"}}
	      }
	    ]
	  },
	  {
	    "remarks": "Broken Aux Relay",
	    "outbounds": [
	      {
	        "tag": "entry",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "b.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
	        "streamSettings": {"network": "raw", "security": "tls", "tlsSettings": {"serverName": "b.example.com"}, "sockopt": {"dialerProxy": "badrelay"}}
	      },
	      {
	        "tag": "badrelay",
	        "protocol": "shadowsocks",
	        "settings": {"servers": [{"address": "bad.example.com", "port": 8388, "method": "aes-256-gcm", "password": ""}]}
	      }
	    ]
	  },
	  {
	    "remarks": "🇳🇱 WG Reserved B64",
	    "outbounds": [
	      {
	        "tag": "proxy",
	        "protocol": "wireguard",
	        "settings": {
	          "secretKey": "` + wgKeyPad + `",
	          "address": ["10.0.0.2/32"],
	          "reserved": "AQID",
	          "peers": [{"publicKey": "` + wgKeyPad + `", "endpoint": "wg1.example.com:51820"}]
	        }
	      }
	    ]
	  },
	  {
	    "remarks": "Bad WG Reserved",
	    "outbounds": [{"tag": "proxy", "protocol": "wireguard", "settings": {"secretKey": "` + wgKeyPad + `", "reserved": [1, 2], "peers": [{"publicKey": "` + wgKeyPad + `", "endpoint": "wg2.example.com:51820"}]}}]
	  },
	  {
	    "remarks": "Bad WG Peer2 Endpoint",
	    "outbounds": [{"tag": "proxy", "protocol": "wireguard", "settings": {"secretKey": "` + wgKeyPad + `", "peers": [{"publicKey": "` + wgKeyPad + `", "endpoint": "wg3.example.com:51820"}, {"publicKey": "` + wgKeyPad + `", "endpoint": "broken"}]}}]
	  },
	  {
	    "remarks": "Bad SS2022 ChaCha Multi",
	    "outbounds": [{"tag": "proxy", "protocol": "shadowsocks", "settings": {"servers": [{"address": "ss.example.com", "port": 8388, "method": "2022-blake3-chacha20-poly1305", "password": "` + wgKeyPad + `:` + wgKeyPad + `"}]}}]
	  },
	  {
	    "remarks": "🇫🇮 Bare Array Remarks",
	    "tag": "proxy",
	    "protocol": "trojan",
	    "settings": {"servers": [{"address": "bare.example.com", "port": 443, "password": "pw"}]},
	    "streamSettings": {"network": "raw", "security": "tls", "tlsSettings": {"serverName": "bare.example.com"}}
	  }
	]`

	srvs, skipped := ParseBody(xrayMulti, "r3", ReservedTags(), true)
	if len(srvs) != 3 {
		t.Fatalf("xrayMulti parsed=%d (want 3), skipped=%+v", len(srvs), skipped)
	}
	skipCount := 0
	for _, sk := range skipped {
		skipCount += sk.Count
	}
	if skipCount != 4 {
		t.Fatalf("xrayMulti skipped=%d (want 4): %+v", skipCount, skipped)
	}
	byID := map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
	}
	de := byID["r3-DE"]
	if len(de.XrayExtra) != 3 {
		t.Fatalf("r3-DE multi-hop DAG should emit 3 unique aux outbounds, got %d: %s", len(de.XrayExtra), de.XrayExtra)
	}
	if !strings.Contains(string(de.Xray), `"port":443`) {
		t.Errorf("r3-DE downloadSettings string port not coerced: %s", de.Xray)
	}
	if !strings.Contains(string(de.XrayExtra[0]), `"password":"`+ss16StdPad+`"`) {
		t.Errorf("r3-DE relay1 SS-2022 key not normalized: %s", de.XrayExtra[0])
	}
	if !strings.Contains(string(de.XrayExtra[1]), `"fingerprint":"chrome"`) ||
		strings.Contains(string(de.XrayExtra[1]), paddedPBK) {
		t.Errorf("r3-DE relay2 REALITY not normalized: %s", de.XrayExtra[1])
	}
	if !strings.Contains(string(byID["r3-NL"].Xray), `"reserved":[1,2,3]`) {
		t.Errorf("r3-NL WG reserved base64 not normalized: %s", byID["r3-NL"].Xray)
	}
	if byID["r3-FI"].Name != "🇫🇮 Bare Array Remarks" {
		t.Errorf("r3-FI bare array item remarks lost: %q", byID["r3-FI"].Name)
	}
	validateServersAgainstRealEngines(t, srvs)

	// 2. JSONC pathological cases: CR-only line comment, escaped backslash before quote,
	//    nested /* /* */ comment.
	crJSONC := "// CR header\r/* a /* b */\r{\"outbounds\":[{\"type\":\"trojan\",\"tag\":\"🇩🇪 Esc\\\\\",\"server\":\"esc.example.com\",\"server_port\":443,\"password\":\"pw\",\"tls\":{\"enabled\":true,\"server_name\":\"esc.example.com\"}},]}"
	if f, _ := DetectBodyFormat(crJSONC); f != FormatSingBoxJSON {
		t.Fatalf("crJSONC format = %q, want sing-box-json", f)
	}
	crSrvs, crSkip := ParseBody(crJSONC, "cr", ReservedTags(), false)
	if len(crSrvs) != 1 || len(crSkip) != 0 || !strings.HasSuffix(crSrvs[0].Name, `\`) {
		t.Fatalf("crJSONC parse: srvs=%+v skipped=%+v", crSrvs, crSkip)
	}

	// 3. VMess URI with cipher in "security" and TLS in "tls", V2RayN gRPC host->authority,
	//    extreme float port rejected cleanly, and Clash YAML AEAD_AES_128_GCM alias.
	vmSecCipher := "vmess://" + uuid + "@vmc.example.com:443?security=aes-128-gcm&tls=1&sni=vmc.example.com#🇩🇪 VMess SecCipher"
	vmGRPCAuth := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{
		"ps":"🇳🇱 VMess gRPC HostAuth","add":"vma.example.com","port":443,"id":"`+uuid+`",
		"net":"grpc","type":"gun","host":"auth.example.com","path":"svc","tls":"reality",
		"sni":"vma.example.com","pbk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","sid":"ab"
	}`))
	vmHugePort := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"ps":"Bad","add":"bad.example.com","port":"1e30","id":"`+uuid+`"}`))
	vmSrvs, vmSkip := ParseLinks([]string{vmSecCipher, vmGRPCAuth, vmHugePort}, "v3", ReservedTags(), true)
	if len(vmSrvs) != 2 || len(vmSkip) != 1 {
		t.Fatalf("vmess review cases: srvs=%d skipped=%+v", len(vmSrvs), vmSkip)
	}
	vByID := map[string]Server{}
	for _, s := range vmSrvs {
		vByID[s.ID] = s
	}
	if !strings.Contains(string(vByID["v3-DE"].Outbound), `"security":"aes-128-gcm"`) ||
		!strings.Contains(string(vByID["v3-DE"].Outbound), `"enabled":true`) {
		t.Errorf("v3-DE vmess security=cipher + tls=1: %s", vByID["v3-DE"].Outbound)
	}
	if !strings.Contains(string(vByID["v3-NL"].Xray), `"authority":"auth.example.com"`) {
		t.Errorf("v3-NL vmess grpc host->authority: %s", vByID["v3-NL"].Xray)
	}

	clashAEAD := "proxies:\n  - name: \"🇫🇮 Clash AEAD\"\n    type: ss\n    server: ss.example.com\n    port: 8388\n    cipher: AEAD_AES_128_GCM\n    password: secret\n"
	clSrvs, clSkip := ParseBody(clashAEAD, "ca", ReservedTags(), false)
	if len(clSrvs) != 1 || len(clSkip) != 0 || !strings.Contains(string(clSrvs[0].Outbound), `"method":"aes-128-gcm"`) {
		t.Fatalf("clash AEAD_AES_128_GCM: srvs=%+v skipped=%+v", clSrvs, clSkip)
	}
	validateServersAgainstRealEngines(t, append(append(crSrvs, vmSrvs...), clSrvs...))
}

func TestXrayGRPCPathRoutingAndXrayHysteriaRealEngines(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"

	// 1. VLESS, Trojan, and VMess gRPC links with Xray custom paths ("/grpc", "a|b"),
	//    multiMode, or distinct authority must route to Xray, while standard gRPC stays on sing-box.
	vmSlash := "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{
		"ps":"🇸🇪 VMess SlashGRPC","add":"vms.example.com","port":443,"id":"`+uuid+`",
		"net":"grpc","type":"gun","path":"/grpc","tls":"tls","sni":"vms.example.com"
	}`))
	links := []string{
		"vless://" + uuid + "@at.example.com:443?encryption=none&type=grpc&serviceName=%2Fgrpc&mode=gun&security=tls&sni=at.example.com&fp=edge&alpn=h2#🇦🇹 VLESS SlashGRPC",
		"vless://" + uuid + "@de.example.com:443?encryption=none&type=grpc&serviceName=plain&mode=gun&security=tls&sni=de.example.com&alpn=h2#🇩🇪 VLESS PlainGRPC",
		"trojan://pw@fr.example.com:443?type=grpc&serviceName=svc%7Cstream&security=tls&sni=fr.example.com#🇫🇷 Trojan PipeGRPC",
		"vless://" + uuid + "@nl.example.com:443?encryption=none&type=grpc&serviceName=plain&mode=multi&security=tls&sni=nl.example.com#🇳🇱 VLESS MultiGRPC",
		"vless://" + uuid + "@fi.example.com:443?encryption=none&type=grpc&serviceName=plain&authority=cdn.example.com&security=tls&sni=fi.example.com#🇫🇮 VLESS AuthGRPC",
		vmSlash,
	}
	srvs, skipped := ParseLinks(links, "gr", ReservedTags(), true)
	if len(srvs) != 6 || len(skipped) != 0 {
		t.Fatalf("ParseLinks gRPC: srvs=%d skipped=%+v", len(srvs), skipped)
	}
	byID := map[string]Server{}
	for _, s := range srvs {
		byID[s.ID] = s
	}
	for _, id := range []string{"gr-AT", "gr-FR", "gr-NL", "gr-FI", "gr-SE"} {
		if byID[id].Via != proto.ViaXray {
			t.Errorf("%s: Via = %q, want xray", id, byID[id].Via)
		}
	}
	if byID["gr-DE"].Via != proto.ViaSingBox {
		t.Errorf("gr-DE plain gRPC: Via = %q, want sing-box", byID["gr-DE"].Via)
	}
	if !strings.Contains(string(byID["gr-AT"].Xray), `"serviceName":"/grpc"`) {
		t.Errorf("gr-AT serviceName lost: %s", byID["gr-AT"].Xray)
	}
	if !strings.Contains(string(byID["gr-NL"].Xray), `"multiMode":true`) {
		t.Errorf("gr-NL multiMode lost: %s", byID["gr-NL"].Xray)
	}
	if !strings.Contains(string(byID["gr-FI"].Xray), `"authority":"cdn.example.com"`) {
		t.Errorf("gr-FI authority lost: %s", byID["gr-FI"].Xray)
	}

	// 2. sing-box JSON carrying an Xray leading-slash gRPC service_name upgrades to Xray.
	sbSlash := `{"outbounds":[{"type":"vless","tag":"🇵🇱 SB SlashGRPC","server":"pl.example.com","server_port":443,"uuid":"` + uuid + `","tls":{"enabled":true,"server_name":"pl.example.com","alpn":["h2"],"utls":{"enabled":true,"fingerprint":"edge"}},"transport":{"type":"grpc","service_name":"/grpc"}}]}`
	sbSrvs, sbSkip := ParseBody(sbSlash, "sbg", ReservedTags(), true)
	if len(sbSrvs) != 1 || len(sbSkip) != 0 || sbSrvs[0].Via != proto.ViaXray ||
		!strings.Contains(string(sbSrvs[0].Xray), `"serviceName":"/grpc"`) ||
		!strings.Contains(string(sbSrvs[0].Xray), `"alpn":["h2"]`) {
		t.Fatalf("sing-box JSON leading-slash gRPC upgrade: srvs=%+v skipped=%+v", sbSrvs, sbSkip)
	}

	// 3. Xray 26 native protocol "hysteria" parses as hysteria2 via Xray and passes xray -test.
	xrHy := `[{"remarks":"🇺🇸 Xray Hysteria2","outbounds":[
		{"tag":"proxy","protocol":"hysteria","settings":{"address":"hy.example.com","port":"8444","version":2},"streamSettings":{"network":"hysteria","hysteriaSettings":{"version":2,"auth":"secret-pass"},"security":"tls","tlsSettings":{"serverName":"hy.example.com","fingerprint":"chrome","alpn":["h3"]}}},
		{"tag":"direct","protocol":"freedom"}
	]}]`
	hySrvs, hySkip := ParseBody(xrHy, "xhy", ReservedTags(), true)
	if len(hySrvs) != 1 || len(hySkip) != 0 {
		t.Fatalf("Xray hysteria parse: srvs=%+v skipped=%+v", hySrvs, hySkip)
	}
	if hySrvs[0].Protocol != "hysteria2" || hySrvs[0].Via != proto.ViaXray || hySrvs[0].Port != 8444 ||
		!strings.Contains(string(hySrvs[0].Xray), `"port":8444`) {
		t.Errorf("Xray hysteria server mismatch: %+v xray=%s", hySrvs[0], hySrvs[0].Xray)
	}

	all := append(append(srvs, sbSrvs...), hySrvs...)
	validateServersAgainstRealEngines(t, all)
}
