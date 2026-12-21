package subs

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetchSendsDeviceHeadersAndReadsMeta(t *testing.T) {
	links := "vless://id@a.example.com:443?security=tls#A\ntrojan://p@b.example.com:443#B\n"
	var seen []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Clone())
		w.Header().Set("profile-title", "base64:"+base64.StdEncoding.EncodeToString([]byte("Мой провайдер")))
		w.Header().Set("subscription-userinfo", "upload=100; download=900; total=5000; expire=1767225600")
		fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(links)))
	}))
	defer srv.Close()

	got, err := Fetch(context.Background(), srv.Client(), srv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 || seen[0].Get("User-Agent") != "sing-box" {
		t.Fatalf("первый запрос: %v", seen)
	}
	for _, h := range seen {
		if h.Get("x-hwid") != "abcdef0123456789" || h.Get("x-device-os") == "" || h.Get("x-ver-os") == "" {
			t.Errorf("заголовки запроса: %v", h)
		}
	}
	if len(got.Links) != 2 || !strings.HasPrefix(got.Links[1], "trojan://") {
		t.Errorf("ссылки: %v", got.Links)
	}
	if got.RawBody != "" {
		t.Errorf("RawBody должен быть пуст для обычных ссылок, а пришёл %d байт", len(got.RawBody))
	}
	if got.Title != "Мой провайдер" {
		t.Errorf("название: %q", got.Title)
	}
	if got.Info == nil || *got.Info.Used != 1000 || *got.Info.Total != 5000 ||
		!got.Info.Expire.Equal(time.Unix(1767225600, 0)) {
		t.Errorf("трафик и срок: %+v", got.Info)
	}
}

func TestFetchErrorsAreWordedForTheUser(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"ошибкой 404": func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) },
		"лимит устройств": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("x-hwid-max-devices-reached", "true")
		},
		"лимит устройств с 403": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("x-hwid-max-devices-reached", "true")
			w.WriteHeader(http.StatusForbidden)
		},
		"не принял это устройство": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("x-hwid-not-supported", "true")
		},
		"зашифровал содержимое": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("encrypt-tag", "QUJDREVG")
			fmt.Fprint(w, "ciphertext")
		},
	}
	for want, h := range cases {
		srv := httptest.NewServer(h)
		_, err := Fetch(context.Background(), srv.Client(), srv.URL, "x")
		srv.Close()
		expected := want
		if want == "лимит устройств с 403" {
			expected = "лимит устройств"
		}
		if err == nil || !strings.Contains(err.Error(), expected) {
			t.Errorf("%s: ожидал ошибку со словами %q, получил %v", want, expected, err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close() // nobody listens any more
	if _, err := Fetch(context.Background(), nil, srv.URL, "x"); err == nil || !strings.Contains(err.Error(), "не удалось связаться") {
		t.Errorf("недоступный сервер: %v", err)
	}
}

func TestSplitLinksPlainAndBase64(t *testing.T) {
	plain := "\uFEFF# comment\n#support-url: https://t.me/example_bot\n#profile-title: base64:" +
		base64.StdEncoding.EncodeToString([]byte("Из тела")) +
		"\nvless://id@a.example.com:443#A\n\nss://x@b.example.com:1#B\n"
	for name, body := range map[string]string{
		"текст":               plain,
		"base64":              base64.StdEncoding.EncodeToString([]byte(plain)),
		"base64 без паддинга": base64.RawStdEncoding.EncodeToString([]byte(plain)),
		"base64 url-safe":     base64.URLEncoding.EncodeToString([]byte(plain)),
		"base64 url-safe без паддинга": base64.RawURLEncoding.EncodeToString([]byte(plain)),
	} {
		got, title, _ := splitLinksAndMeta(body)
		if len(got) != 2 {
			t.Errorf("%s: ссылок %d, ожидал 2: %v", name, len(got), got)
		}
		if title != "Из тела" {
			t.Errorf("%s: profile-title из тела = %q", name, title)
		}
	}
}

func TestParseUserInfo(t *testing.T) {
	if ParseUserInfo("") != nil || ParseUserInfo("garbage") != nil {
		t.Error("пустой и битый заголовок должны давать nil")
	}
	// Zero total and zero expire are how panels say "no limit".
	info := ParseUserInfo("upload=5; download=7; total=0; expire=0")
	if info == nil || *info.Used != 12 || info.Total != nil || info.Expire != nil {
		t.Errorf("безлимит: %+v", info)
	}
	// +Inf, NaN, and overflowing floats must be rejected instead of overflowing int64.
	if got := ParseUserInfo("upload=+Inf; download=NaN; total=1e30; expire=Inf"); got != nil {
		t.Errorf("+Inf/NaN/overflow must yield nil, got %+v", got)
	}
	partial := ParseUserInfo("upload=+Inf; download=500; total=1000; expire=NaN")
	if partial == nil || partial.Used == nil || *partial.Used != 500 || partial.Total == nil || *partial.Total != 1000 || partial.Expire != nil {
		t.Errorf("partial finite UserInfo: %+v", partial)
	}
}

// A sing-box config as Remnawave serves it to "sing-box": its DNS and
// rule-set addresses must not be taken for servers.
const singBoxConfig = `{
  "dns": {"servers": [{"tag": "dns-remote", "address": "https://1.1.1.1/dns-query"}]},
  "outbounds": [{"type": "vless", "tag": "DE", "server": "de.example.com", "server_port": 443}],
  "route": {"rule_set": [{"tag": "geoip-ru", "url": "https://rules.example.com/geoip-ru.srs"}]}
}`

func TestFetchAsksAgainForTheListWhenAConfigCame(t *testing.T) {
	var agents, hwids []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.UserAgent())
		hwids = append(hwids, r.Header.Get("x-hwid"))
		if r.UserAgent() == "sing-box" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, singBoxConfig)
			return
		}
		w.Header().Set("profile-title", "Провайдер")
		fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte("vless://id@de.example.com:443?security=tls#DE\n")))
	}))
	defer srv.Close()

	got, err := Fetch(context.Background(), srv.Client(), srv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Links) != 1 || !strings.HasPrefix(got.Links[0], "vless://") || got.Title != "Провайдер" {
		t.Errorf("второй ответ не прочитан: %+v", got)
	}
	if len(agents) != 2 || agents[0] != "sing-box" || agents[1] != listAgent {
		t.Errorf("User-Agent запросов: %v", agents)
	}
	if hwids[1] != "abcdef0123456789" {
		t.Errorf("повтор без x-hwid: панель увидела бы новое устройство")
	}
	if got.MovedTo != "" {
		t.Errorf("адрес не менялся, а MovedTo = %q", got.MovedTo)
	}
}

func TestFetchGivesUpOnConfigsWithAClearReason(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		fmt.Fprint(w, singBoxConfig)
	}))
	defer srv.Close()
	_, err := Fetch(context.Background(), srv.Client(), srv.URL, "abcdef0123456789")
	if err == nil || !strings.Contains(err.Error(), "готовые настройки") {
		t.Errorf("ошибка: %v", err)
	}
	if n != len(fetchAgents) {
		t.Errorf("запросов %d, а нужно %d: %v", n, len(fetchAgents), fetchAgents)
	}
}

func TestFetchFallsBackToHappOnPanelRestrictions(t *testing.T) {
	const realLink = "vless://11111111-1111-4111-8111-111111111111@de.example.com:443?security=tls#DE\n"
	cases := map[string]http.HandlerFunc{
		"403 для sing-box и v2rayN": func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.UserAgent(), "Happ/") {
				fmt.Fprint(w, realLink)
				return
			}
			w.WriteHeader(http.StatusForbidden)
		},
		"заглушка 0.0.0.0:1 для sing-box": func(w http.ResponseWriter, r *http.Request) {
			if r.UserAgent() == "sing-box" {
				fmt.Fprint(w, "vless://00000000-0000-0000-0000-000000000000@0.0.0.0:1#App%20not%20supported\n")
				return
			}
			fmt.Fprint(w, realLink)
		},
		"Clash YAML для sing-box": func(w http.ResponseWriter, r *http.Request) {
			if r.UserAgent() == "sing-box" {
				fmt.Fprint(w, "mixed-port: 7890\nproxies:\n  - name: DE\n    type: vless\n")
				return
			}
			fmt.Fprint(w, realLink)
		},
		"x-hwid-not-supported только для sing-box": func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.UserAgent(), "Happ/") {
				w.Header().Set("x-hwid-not-supported", "true")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			fmt.Fprint(w, realLink)
		},
	}
	for name, h := range cases {
		var hwids []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Sec-Fetch-Mode") == "" {
				hwids = append(hwids, r.Header.Get("x-hwid"))
			}
			h(w, r)
		}))
		got, err := Fetch(context.Background(), srv.Client(), srv.URL, "abcdef0123456789")
		srv.Close()
		if err != nil || len(got.Links) != 1 {
			t.Errorf("%s: got=%+v err=%v", name, got, err)
		}
		for _, hw := range hwids {
			if hw != "abcdef0123456789" {
				t.Errorf("%s: сменился x-hwid: %v", name, hwids)
			}
		}
	}
}

func TestFetchWithFallbackUsesBackupURL(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-hwid") != "abcdef0123456789" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, "trojan://pw@de.example.com:443#DE\n")
	}))
	defer backup.Close()

	got, err := FetchWithFallback(context.Background(), primary.Client(), primary.URL, backup.URL, "abcdef0123456789")
	if err != nil || len(got.Links) != 1 || !strings.HasPrefix(got.Links[0], "trojan://") {
		t.Fatalf("fallback-url не сработал: %+v, %v", got, err)
	}
}

func TestFetchFollowsARedirectToAnAppLink(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/r":
			http.Redirect(w, r, "happ://add/"+srv.URL+"/list#Мой", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "happ://add/"+srv.URL+"/loop", http.StatusFound)
		case "/crypt":
			http.Redirect(w, r, "happ://crypt5/QUJDREVG", http.StatusFound)
		case "/hop":
			http.Redirect(w, r, "/r", http.StatusFound) // an ordinary redirect first
		case "/list":
			if r.Header.Get("x-hwid") == "" {
				http.Error(w, "no hwid", http.StatusForbidden)
				return
			}
			fmt.Fprint(w, "trojan://p@de.example.com:443#DE\n")
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	for _, path := range []string{"/r", "/hop"} {
		got, err := Fetch(ctx, srv.Client(), srv.URL+path, "abcdef0123456789")
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if got.MovedTo != srv.URL+"/list" || len(got.Links) != 1 {
			t.Errorf("%s: %+v", path, got)
		}
	}
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/crypt", "abcdef0123456789"); err == nil ||
		!strings.Contains(err.Error(), "зашифрованной для приложения Happ") {
		t.Errorf("зашифрованная ссылка: %v", err)
	}
	if _, err := Fetch(ctx, srv.Client(), srv.URL+"/loop", "abcdef0123456789"); err == nil ||
		!strings.Contains(err.Error(), "отправил в приложение") {
		t.Errorf("переадресация по кругу: %v", err)
	}
}

func TestFetchKeepsNonXrayFallbackConfigWhenXrayJSONAlsoServed(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	sbBody := `{"outbounds":[{"type":"vless","tag":"🇩🇪 SB","server":"sb.example.com","server_port":443,"uuid":"` + uuid + `","tls":{"enabled":true,"server_name":"sb.example.com"}}]}`
	xrBody := `[{"remarks":"🇩🇪 XR","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"xr.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"raw","security":"tls","tlsSettings":{"serverName":"xr.example.com"}}}]}]`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() == "sing-box" {
			w.Header().Set("profile-title", "Panel SB")
			fmt.Fprint(w, sbBody)
			return
		}
		fmt.Fprint(w, xrBody)
	}))
	defer srv.Close()

	got, err := Fetch(context.Background(), srv.Client(), srv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatalf("Fetch mixed config agents: %v", err)
	}
	if f, _ := DetectBodyFormat(got.RawBody); f != FormatXrayJSON {
		t.Errorf("RawBody format = %q, want xray-json", f)
	}
	if f, _ := DetectBodyFormat(got.FallbackRawBody); f != FormatSingBoxJSON {
		t.Errorf("FallbackRawBody format = %q, want sing-box-json", f)
	}
	if got.Title != "Panel SB" {
		t.Errorf("Title from fallback config lost: %q", got.Title)
	}
}

func TestFetchUpgradesLinksToEnrichedXrayJSON(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	// 1. Panel returns plain vless:// links to "sing-box" and Xray JSON with
	//    dialerProxy="fragment" to v2rayN/Happ: must upgrade to RawBody while
	//    preserving Links as non-Xray fallback and stopping once v2rayN succeeds.
	fragLinks := "vless://" + uuid + "@at.example.com:443?type=grpc&serviceName=%2Fgrpc&mode=gun&security=tls&sni=at.example.com&alpn=h2#AT\n" +
		"vless://" + uuid + "@pl.example.com:443?flow=xtls-rprx-vision&type=tcp&security=reality&sni=pl.example.com&pbk=" + pbk + "#PL\n"
	fragJSON := `[
		{"remarks":"AT","outbounds":[
			{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"at.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"grpc","security":"tls","tlsSettings":{"serverName":"at.example.com","alpn":["h2"]},"grpcSettings":{"serviceName":"/grpc"},"sockopt":{"dialerProxy":"fragment"}}},
			{"tag":"fragment","protocol":"freedom","settings":{"fragment":{"packets":"tlshello","length":"50-100","interval":"10-20"}}}
		]},
		{"remarks":"PL","outbounds":[
			{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"pl.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none","flow":"xtls-rprx-vision"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"serverName":"pl.example.com","publicKey":"` + pbk + `","fingerprint":"firefox"}}}
		]}
	]`
	var fragAgents []string
	fragSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fragAgents = append(fragAgents, r.UserAgent())
		if r.UserAgent() == "sing-box" {
			w.Header().Set("profile-title", "FragPanel")
			fmt.Fprint(w, base64.StdEncoding.EncodeToString([]byte(fragLinks)))
			return
		}
		fmt.Fprint(w, fragJSON)
	}))
	defer fragSrv.Close()

	got, err := Fetch(context.Background(), fragSrv.Client(), fragSrv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatalf("fragment-enriched fetch: %v", err)
	}
	if f, _ := DetectBodyFormat(got.RawBody); f != FormatXrayJSON {
		t.Errorf("expected upgraded FormatXrayJSON, got %q", f)
	}
	if len(got.Links) != 2 || got.Title != "FragPanel" {
		t.Errorf("expected fallback links and preserved title, got links=%d title=%q", len(got.Links), got.Title)
	}
	if len(fragAgents) != 2 || fragAgents[0] != "sing-box" || fragAgents[1] != listAgent {
		t.Errorf("expected early stop on v2rayN upgrade, got agents=%v", fragAgents)
	}

	// 2. Panel returns links (Hysteria2 + VLESS) to "sing-box" and Xray JSON
	//    without any fragment/finalmask to v2rayN/Happ: must keep plain links
	//    so Hysteria2 stays native in sing-box.
	plainLinks := "hysteria2://secret@hy.example.com:8443/?sni=hy.example.com#HY\n" +
		"vless://" + uuid + "@r.example.com:443?security=reality&sni=r.example.com&pbk=" + pbk + "#RL\n"
	plainXrayJSON := `[
		{"remarks":"HY","outbounds":[{"tag":"proxy","protocol":"hysteria","settings":{"address":"hy.example.com","port":8443,"version":2},"streamSettings":{"network":"hysteria","hysteriaSettings":{"version":2,"auth":"secret"},"security":"tls","tlsSettings":{"serverName":"hy.example.com","alpn":["h3"]}}}]},
		{"remarks":"RL","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"r.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"serverName":"r.example.com","publicKey":"` + pbk + `","fingerprint":"chrome"}}}]}
	]`
	noFragSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() == "sing-box" {
			fmt.Fprint(w, plainLinks)
			return
		}
		fmt.Fprint(w, plainXrayJSON)
	}))
	defer noFragSrv.Close()

	gotNoFrag, err := Fetch(context.Background(), noFragSrv.Client(), noFragSrv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatalf("no-fragment fetch: %v", err)
	}
	if gotNoFrag.RawBody != "" || len(gotNoFrag.Links) != 2 {
		t.Errorf("Xray JSON without DPI-bypass must not replace plain links: rawLen=%d links=%d", len(gotNoFrag.RawBody), len(gotNoFrag.Links))
	}

	// 3. Panel returns clean links to "sing-box", protocol-dropping JSON to v2rayN,
	//    and balancer-bloated multi-proxy JSON to Happ: must keep plain links.
	v2DropHy := `[
		{"remarks":"RL","outbounds":[
			{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"r.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"serverName":"r.example.com","publicKey":"` + pbk + `","fingerprint":"chrome"},"sockopt":{"dialerProxy":"fragment"}}},
			{"tag":"fragment","protocol":"freedom","settings":{"fragment":{"packets":"tlshello","length":"50-100","interval":"10-20"}}}
		]},
		{"remarks":"RL2","outbounds":[
			{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"r2.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"serverName":"r2.example.com","publicKey":"` + pbk + `","fingerprint":"chrome"}}}
		]}
	]`
	happBalancerBloat := `[
		{"remarks":"AUTO","outbounds":[
			{"tag":"a1","protocol":"hysteria","settings":{"address":"hy.example.com","port":8443,"version":2},"streamSettings":{"network":"hysteria","hysteriaSettings":{"version":2,"auth":"secret"},"security":"tls","tlsSettings":{"serverName":"hy.example.com"},"finalmask":{"udp":[{"type":"salamander"}]}}},
			{"tag":"a2","protocol":"vless","settings":{"vnext":[{"address":"r.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"serverName":"r.example.com","publicKey":"` + pbk + `","fingerprint":"chrome"}}},
			{"tag":"a3","protocol":"vless","settings":{"vnext":[{"address":"r.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"tcp","security":"reality","realitySettings":{"serverName":"r.example.com","publicKey":"` + pbk + `","fingerprint":"chrome"}}}
		]}
	]`
	bloatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.UserAgent() == "sing-box":
			fmt.Fprint(w, plainLinks)
		case r.UserAgent() == listAgent:
			fmt.Fprint(w, v2DropHy)
		default:
			fmt.Fprint(w, happBalancerBloat)
		}
	}))
	defer bloatSrv.Close()

	gotBloat, err := Fetch(context.Background(), bloatSrv.Client(), bloatSrv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatalf("balancer-bloat fetch: %v", err)
	}
	if gotBloat.RawBody != "" || len(gotBloat.Links) != 2 {
		t.Errorf("protocol-dropping or balancer-bloated JSON must not replace links: rawLen=%d links=%d", len(gotBloat.RawBody), len(gotBloat.Links))
	}

	// 4. Panel returns links to "sing-box", 403 to v2rayN, and finalmask Xray JSON
	//    to Happ: must upgrade via Happ.
	happFMJSON := `[{"remarks":"AT","outbounds":[{"tag":"proxy","protocol":"vless","settings":{"vnext":[{"address":"at.example.com","port":443,"users":[{"id":"` + uuid + `","encryption":"none"}]}]},"streamSettings":{"network":"grpc","security":"tls","tlsSettings":{"serverName":"at.example.com"},"grpcSettings":{"serviceName":"/grpc"},"finalmask":{"tcp":[{"type":"fragment"}]}}}]}]`
	happOnlySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.UserAgent() == "sing-box":
			fmt.Fprint(w, "vless://"+uuid+"@at.example.com:443?type=grpc&serviceName=%2Fgrpc&security=tls&sni=at.example.com#AT\n")
		case r.UserAgent() == listAgent:
			w.WriteHeader(http.StatusForbidden)
		default:
			fmt.Fprint(w, happFMJSON)
		}
	}))
	defer happOnlySrv.Close()

	gotHapp, err := Fetch(context.Background(), happOnlySrv.Client(), happOnlySrv.URL, "abcdef0123456789")
	if err != nil {
		t.Fatalf("happ-only upgrade fetch: %v", err)
	}
	if f, _ := DetectBodyFormat(gotHapp.RawBody); f != FormatXrayJSON || len(gotHapp.Links) != 1 {
		t.Errorf("expected Happ finalmask upgrade + fallback links, got format=%q links=%d", f, len(gotHapp.Links))
	}

	// 5. Fallback probe errors (429 / 500) must never fail a working sing-box link fetch.
	rateLimitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() == "sing-box" {
			fmt.Fprint(w, plainLinks)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer rateLimitSrv.Close()

	gotRL, err := Fetch(context.Background(), rateLimitSrv.Client(), rateLimitSrv.URL, "abcdef0123456789")
	if err != nil || gotRL.RawBody != "" || len(gotRL.Links) != 2 {
		t.Errorf("rate-limited fallback probe broke link fetch: got=%+v err=%v", gotRL, err)
	}
}
