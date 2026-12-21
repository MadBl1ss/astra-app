package xray

import (
	"encoding/json"
	"strings"
	"testing"

	"strelka/internal/testjson"
)

func TestNeeds(t *testing.T) {
	cases := map[string]bool{
		"security=reality&type=tcp":             true,
		"security=tls&type=xhttp":               true,
		"security=tls&type=kcp":                 true,
		"security=tls&type=tcp&headerType=http": true,
		"security=tls&type=tcp&fm=%7B%7D":       true,
		"security=tls&type=tcp&fm=123":          false,
		"security=tls&type=tcp&fm=%5B%5D":       false,
		"security=reality&type=h2":              false,
		"security=reality&type=http":            false,
		"security=tls&type=ws":                  false,
		"security=none&type=grpc":                                  false,
		"security=tls&type=grpc&serviceName=grpc":                  false,
		"security=tls&type=grpc&serviceName=%2Fgrpc&mode=gun":      true,
		"security=tls&type=grpc&serviceName=svc%7Cstream":          true,
		"security=tls&type=grpc&serviceName=grpc&mode=multi":       true,
		"security=tls&type=grpc&serviceName=grpc&sni=a&authority=b": true,
		"security=tls&type=grpc&serviceName=grpc&sni=a&authority=a": false,
		"encryption=mlkem768x25519plus.x":                          true,
		"security=tls&type=tcp&encryption=":     false,
	}
	for q, want := range cases {
		u, _, _, _ := SplitLink("vless://id@h:443?" + q)
		if got := Needs(u.Query()); got != want {
			t.Errorf("%s: получил %v, ожидал %v", q, got, want)
		}
	}
}

func TestOutbound(t *testing.T) {
	realityTCP := "vless://uid@r.example.com:443?encryption=none&flow=xtls-rprx-vision&type=tcp&security=reality&sni=a.com&fp=edge&pbk=PBK&sid=ab12&spx=%2F" +
		`&fm=%7B%22tcp%22%3A%5B%7B%22type%22%3A%22fragment%22%7D%5D%7D#DE 100% speed`
	ob, name, err := Outbound(realityTCP)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ob)
	for path, want := range map[string]string{
		"protocol":                                 "vless",
		"settings.vnext.0.address":                 "r.example.com",
		"settings.vnext.0.port":                    "443",
		"settings.vnext.0.users.0.id":              "uid",
		"settings.vnext.0.users.0.flow":            "xtls-rprx-vision",
		"streamSettings.network":                   "raw",
		"streamSettings.security":                  "reality",
		"streamSettings.realitySettings.publicKey": "PBK",
		"streamSettings.realitySettings.shortId":   "ab12",
		"streamSettings.realitySettings.spiderX":   "/",
		"streamSettings.finalmask.tcp.0.type":      "fragment",
	} {
		if got := testjson.Get(b, path); got != want {
			t.Errorf("%s = %q, ожидал %q", path, got, want)
		}
	}
	if name != "DE 100% speed" {
		t.Errorf("имя %q", name)
	}

	// Non-TCP transports drop flow (Xray rejects Vision over gRPC/WS/XHTTP);
	// gRPC authority is preserved.
	grpc := "vless://uid@g.example.com?flow=xtls-rprx-vision&type=grpc&serviceName=g&authority=auth.example.com&security=reality&sni=a.com&pbk=PBK#g"
	ob, _, err = Outbound(grpc)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(ob)
	if testjson.Get(b, "settings.vnext.0.port") != "443" ||
		testjson.Get(b, "settings.vnext.0.users.0.flow") != "" ||
		testjson.Get(b, "streamSettings.grpcSettings.authority") != "auth.example.com" {
		t.Errorf("grpc outbound: %s", b)
	}

	// KCP transport: Xray 26+ removed allowInsecure, so allowInsecure=true is
	// omitted while pcs/vcn replacements are forwarded.
	kcp := "vless://uid@k.example.com:443?type=kcp&seed=sec&headerType=dtls&security=tls&sni=k.example.com&allowInsecure=true&vcn=k.example.com#k"
	ob, _, err = Outbound(kcp)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(ob)
	if testjson.Get(b, "streamSettings.network") != "kcp" ||
		testjson.Get(b, "streamSettings.kcpSettings.seed") != "sec" ||
		testjson.Get(b, "streamSettings.kcpSettings.header.type") != "dtls" ||
		testjson.Get(b, "streamSettings.tlsSettings.allowInsecure") != "" ||
		testjson.Get(b, "streamSettings.tlsSettings.verifyPeerCertByName") != "k.example.com" {
		t.Errorf("kcp outbound: %s", b)
	}

	xhttp := "vless://uid@x.example.com:443?encryption=none&type=xhttp&path=%2Fmedia%2F&host=x.example.com&mode=packet-up" +
		"&extra=%7B%22xPaddingBytes%22%3A%2248-300%22%7D&security=tls&sni=cdn.example.net&fp=firefox&alpn=h2%2Chttp%2F1.1#y"
	ob, _, err = Outbound(xhttp)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(ob)
	for path, want := range map[string]string{
		"streamSettings.network":                           "xhttp",
		"streamSettings.xhttpSettings.path":                "/media/",
		"streamSettings.xhttpSettings.mode":                "packet-up",
		"streamSettings.xhttpSettings.extra.xPaddingBytes": "48-300",
		"streamSettings.tlsSettings.serverName":            "cdn.example.net",
		"streamSettings.tlsSettings.alpn.1":                "http/1.1",
		"streamSettings.tlsSettings.fingerprint":           "firefox",
	} {
		if got := testjson.Get(b, path); got != want {
			t.Errorf("xhttp %s = %q, ожидал %q", path, got, want)
		}
	}

	// XHTTP extra downloadSettings: allowInsecure, foreign sockopt mark/interface,
	// and non-"direct" dangling dialerProxy must be stripped; string port is
	// coerced to int; "direct" dialerProxy and normalized fingerprints are kept.
	xhttpDL := `vless://uid@x.example.com:443?encryption=none&type=xhttp&path=%2F&security=tls&sni=x.example.com&fm=123&extra=` +
		`%7B%22downloadSettings%22%3A%7B%22address%22%3A%22dl.example.com%22%2C%22port%22%3A%22443%22%2C%22network%22%3A%22xhttp%22%2C%22security%22%3A%22tls%22%2C%22tlsSettings%22%3A%7B%22serverName%22%3A%22dl.example.com%22%2C%22allowInsecure%22%3Atrue%2C%22fingerprint%22%3A%22bogus%22%7D%2C%22sockopt%22%3A%7B%22mark%22%3A255%2C%22interface%22%3A%22eth0%22%2C%22dialerProxy%22%3A%22dangling-tag%22%7D%7D%7D#dl`
	ob, _, err = Outbound(xhttpDL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(ob)
	if strings.Contains(string(b), "allowInsecure") || strings.Contains(string(b), `"mark"`) ||
		strings.Contains(string(b), `"interface"`) || strings.Contains(string(b), `"dialerProxy"`) ||
		strings.Contains(string(b), `"finalmask"`) {
		t.Errorf("xhttp downloadSettings / non-object fm not sanitized: %s", b)
	}
	if !strings.Contains(string(b), `"port":443`) {
		t.Errorf("xhttp downloadSettings string port not coerced to int: %s", b)
	}
	if got := testjson.Get(b, "streamSettings.xhttpSettings.extra.downloadSettings.tlsSettings.fingerprint"); got != "chrome" {
		t.Errorf("xhttp downloadSettings fingerprint = %q, want chrome", got)
	}

	xhttpDirectDP := `vless://uid@x.example.com:443?encryption=none&type=xhttp&path=%2F&security=tls&sni=x.example.com&extra=` +
		`%7B%22downloadSettings%22%3A%7B%22address%22%3A%22dl.example.com%22%2C%22port%22%3A443%2C%22network%22%3A%22xhttp%22%2C%22security%22%3A%22tls%22%2C%22sockopt%22%3A%7B%22dialerProxy%22%3A%22direct%22%7D%7D%7D#dl2`
	ob, _, err = Outbound(xhttpDirectDP)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(ob)
	if got := testjson.Get(b, "streamSettings.xhttpSettings.extra.downloadSettings.sockopt.dialerProxy"); got != "direct" {
		t.Errorf("xhttp downloadSettings direct dialerProxy = %q, want direct", got)
	}

	// Legacy XTLS flows (xtls-rprx-direct, xtls-rprx-splice) must be stripped for Xray 26,
	// while xtls-rprx-vision-udp443 and case-normalized vision are kept.
	for _, tc := range []struct {
		link, wantFlow string
	}{
		{"vless://uid@f.example.com:443?flow=xtls-rprx-direct&security=tls&sni=f.example.com#d", ""},
		{"vless://uid@f.example.com:443?flow=xtls-rprx-splice&security=reality&sni=f.example.com&pbk=PBK#s", ""},
		{"vless://uid@f.example.com:443?flow=XTLS-RPRX-VISION&security=tls&sni=f.example.com#u", "xtls-rprx-vision"},
		{"vless://uid@f.example.com:443?flow=xtls-rprx-vision-udp443&security=reality&sni=f.example.com&pbk=PBK#v", "xtls-rprx-vision-udp443"},
		{"vless://uid@f.example.com:443?flow=xtls-rprx-vision&security=none&encryption=mlkem768x25519plus.x#pq", "xtls-rprx-vision"},
		{"vless://uid@f.example.com:443?flow=xtls-rprx-vision&security=none&encryption=none#plain", ""},
	} {
		ob, _, err = Outbound(tc.link)
		if err != nil {
			t.Fatalf("%s: %v", tc.link, err)
		}
		b, _ = json.Marshal(ob)
		if got := testjson.Get(b, "settings.vnext.0.users.0.flow"); got != tc.wantFlow {
			t.Errorf("%s: flow = %q, want %q", tc.link, got, tc.wantFlow)
		}
	}
}

func TestBuild(t *testing.T) {
	b, err := Build([]Server{
		{Tag: "a-DE", Port: 17100, Outbound: json.RawMessage(`{"tag":"a-DE","protocol":"vless"}`)},
		{Tag: "b-LV", Port: 17101, Outbound: json.RawMessage(`{"tag":"b-LV","protocol":"vless"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if testjson.Get(b, "inbounds.1.port") != "17101" || testjson.Get(b, "inbounds.1.listen") != "127.0.0.1" ||
		testjson.Get(b, "inbounds.0.settings.udp") != "true" {
		t.Errorf("inbounds: %s", testjson.Get(b, "inbounds"))
	}
	rule := testjson.Find(b, "routing.rules", "outboundTag", "b-LV")
	if testjson.Get(rule, "inboundTag.0") != "in-b-LV" {
		t.Errorf("routing: %s", testjson.Get(b, "routing"))
	}
	if !strings.Contains(string(b), `"protocol": "freedom"`) {
		t.Error("нет direct")
	}
	// The daemon reads Xray's stderr; a log file would hide a failed start.
	if testjson.Get(b, "log.error") != "" {
		t.Errorf("лог Xray должен идти в stderr: %s", testjson.Get(b, "log"))
	}
}

func TestAssignPortsKeepsServersInPlace(t *testing.T) {
	blocked := map[int]bool{BasePort + 1: true} // a port Windows reserved
	free := func(p int) bool { return !blocked[p] }

	first, err := AssignPorts([]string{"a", "b", "c"}, nil, free)
	if err != nil {
		t.Fatal(err)
	}
	if first["a"] != BasePort || first["b"] != BasePort+2 || first["c"] != BasePort+3 {
		t.Errorf("первая раздача: %v", first)
	}

	// "a" left the subscription, "d" joined; "b" and "c" are in use and now
	// look busy to the probe, yet they must stay where they are.
	blocked[BasePort+2], blocked[BasePort+3] = true, true
	second, err := AssignPorts([]string{"b", "c", "d"}, first, free)
	if err != nil {
		t.Fatal(err)
	}
	if second["b"] != first["b"] || second["c"] != first["c"] {
		t.Errorf("серверы переехали: было %v, стало %v", first, second)
	}
	if second["d"] != BasePort {
		t.Errorf("новый сервер должен занять освободившийся порт %d, а получил %d", BasePort, second["d"])
	}
	seen := map[int]string{}
	for tag, p := range second {
		if other, dup := seen[p]; dup {
			t.Errorf("порт %d выдан дважды: %s и %s", p, other, tag)
		}
		seen[p] = tag
	}
}
