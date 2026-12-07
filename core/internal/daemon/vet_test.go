package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"strelka/internal/confgen"
	"strelka/internal/profile"
	"strelka/internal/xray"
	"strelka/proto"
)

func TestTranslateEngineError(t *testing.T) {
	cases := map[string]string{
		"sing-box check: exit status 1: FATAL initialize outbound[0]: unknown method: foo":                                        "Shadowsocks",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: decode public_key: bad":                                     "REALITY",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: decode short_id: odd length":                                "shortId",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: unknown uTLS fingerprint: bad":                              "fingerprint",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: unsupported flow: bad":                                      "flow",
		`xray -test: exit status 23: infra/conf: VLESS users: "flow" doesn't support "xtls-rprx-direct" in this version`:          "flow",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: missing obfs password":                                      "обфускации",
		"xray -test: exit status 23: infra/conf: Shadowsocks password is not specified.":                                          "пароль сервера",
		"xray -test: exit status 23: infra/conf: invalid WireGuard secret key: failed to deserialize key":                         "WireGuard",
		"xray -test: exit status 23: infra/conf: failed to deserialize key > illegal base64 data":                                 "WireGuard",
		"xray -test: exit status 23: proxy/shadowsocks_2022: invalid key: bad > proxy/shadowsocks_2022: bad key":                  "Shadowsocks 2022",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: Shadowsocks 2022 EIH support only available in AES ciphers": "Shadowsocks 2022",
		"sing-box check: exit status 1: FATAL initialize endpoint[0]: invalid reserved value for peer 0, required 3 bytes, got 2": "reserved для WireGuard",
		`xray -test: exit status 23: infra/conf: "reserved" should be empty or 3 bytes`:                                           "reserved для WireGuard",
		"xray -test: exit status 23: infra/conf: invalid WireGuard publicKey: bad":                                                "ключ WireGuard",
		"sing-box check: exit status 1: FATAL initialize endpoint[0]: decode pre shared key for peer 0: illegal base64 data":      "ключ шифрования",
		`xray -test: exit status 23: infra/conf: VLESS users: unsupported "encryption": aes-128-gcm`:                              "шифрования VLESS",
		"xray -test: exit status 23: infra/conf: Failed to build XHTTP config. > infra/conf: unsupported mode: bogus":             "режим XHTTP",
		`xray -test: exit status 23: infra/conf: invalid "publicKey": bad`:                                                        "REALITY",
		"xray -test: exit status 23: vless without TLS or other encryption is prohibited unless private":                          "Xray",
		"sing-box check: exit status 1: FATAL initialize endpoint[0]: missing allowed ips for peer 0":                             "WireGuard",
		`sing-box check: exit status 1: FATAL decode config: json: unknown field "foo"`:                                           "параметров сервера",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: missing password":                                           "пароль сервера",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: uTLS is required by reality":                                "uTLS",
		"sing-box check: exit status 1: FATAL initialize outbound[0]: bad port range: 20000-30000":                                "диапазон портов",
		"xray -test: exit status 23: The feature HTTP transport has been removed":                                                 "HTTP/2",
		"sing-box check: exit status 1: outbounds[0].server_port: invalid":                                                        "порт сервера",
		"sing-box check: exit status 1: unsupported packet encoding":                                                              "движок не принял настройки сервера",
		"sing-box check: exit status 1: invalid transport option":                                                                 "движок не принял настройки сервера",
		"completely unfamiliar failure": "движок не принял настройки сервера",
	}
	for raw, want := range cases {
		if got := translateEngineError(errors.New(raw)); !strings.Contains(got, want) {
			t.Errorf("%q -> %q, want substring %q", raw, got, want)
		}
	}
	// Substring "port" inside "unsupported" / "transport" must never trigger the port message.
	for _, raw := range []string{"unsupported packet encoding", "invalid transport option"} {
		if got := translateEngineError(errors.New(raw)); strings.Contains(got, "порт") {
			t.Errorf("%q falsely reported port error: %q", raw, got)
		}
	}
}

// Binary isolation keeps all valid servers, skips only poisoned ones with exact
// Russian reasons, never touches another subscription, and rolls back a single
// subscription cleanly when 0 of its servers survive.
func TestVetAndFilterBinaryIsolationWithRealEngines(t *testing.T) {
	sbExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "sing-box.exe"))
	xrExe, _ := filepath.Abs(filepath.Join("..", "..", "..", "engines", "xray.exe"))
	if _, err := os.Stat(sbExe); err != nil {
		t.Skip("engines/sing-box.exe not present")
	}
	if _, err := os.Stat(xrExe); err != nil {
		t.Skip("engines/xray.exe not present")
	}

	paths := emptyData(t)
	// Stand-in xray file so d.hasXray() is true.
	if err := os.WriteFile(paths.Engine(xrayName), []byte("stand-in"), 0o700); err != nil {
		t.Fatal(err)
	}

	var boxChecks, xrayChecks atomic.Int32
	r := startRigWith(t, paths, "ok", func(o *Options) {
		o.NoTUN = true
		o.CheckConfig = func(ctx context.Context, cfgPath string) error {
			boxChecks.Add(1)
			return confgen.Check(ctx, sbExe, cfgPath, paths.Data)
		}
		o.CheckXray = func(ctx context.Context, cfgPath string) error {
			xrayChecks.Add(1)
			return xray.Test(ctx, xrExe, cfgPath, paths.Data)
		}
	})

	const uuid = "11111111-1111-4111-8111-111111111111"
	const pbk = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

	// 1. Existing Subscription A: 2 valid servers (1 sing-box + 1 Xray).
	subA := newSubServer(t,
		"vless://"+uuid+"@a1.example.com:443?security=tls&sni=a1.example.com#[DE] Keep1",
		"vless://"+uuid+"@a2.example.com:443?security=reality&sni=a2.example.com&pbk="+pbk+"&sid=ab#[NL] Keep2",
	)
	var addA proto.SubsAddResult
	if err := r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subA.URL, Name: "keep"}, &addA); err != nil {
		t.Fatalf("add sub A: %v", err)
	}
	// Fast path: adding valid sub A took only 1 sing-box + 1 xray check.
	if boxChecks.Load() != 1 || xrayChecks.Load() != 1 {
		t.Errorf("fast path checks = (box=%d, xray=%d), want (1, 1)", boxChecks.Load(), xrayChecks.Load())
	}

	// 2. Subscription B (sing-box JSON): 8 valid sing-box + 2 valid Xray (REALITY)
	//    + 1 poisoned sing-box server (unknown JSON field) -> 10 survive, 1 skipped.
	var sbOutbounds []map[string]any
	for i := 1; i <= 8; i++ {
		sbOutbounds = append(sbOutbounds, map[string]any{
			"type":        "vless",
			"tag":         fmt.Sprintf("[S%02d] Valid SB %d", i, i),
			"server":      fmt.Sprintf("sb%d.example.com", i),
			"server_port": 443,
			"uuid":        uuid,
			"tls":         map[string]any{"enabled": true, "server_name": fmt.Sprintf("sb%d.example.com", i)},
		})
	}
	for i := 1; i <= 2; i++ {
		sbOutbounds = append(sbOutbounds, map[string]any{
			"type":        "vless",
			"tag":         fmt.Sprintf("[X%02d] Valid XR %d", i, i),
			"server":      fmt.Sprintf("xr%d.example.com", i),
			"server_port": 443,
			"uuid":        uuid,
			"tls": map[string]any{
				"enabled":     true,
				"server_name": fmt.Sprintf("xr%d.example.com", i),
				"utls":        map[string]any{"enabled": true, "fingerprint": "chrome"},
				"reality":     map[string]any{"enabled": true, "public_key": pbk, "short_id": "ab12"},
			},
		})
	}
	sbOutbounds = append(sbOutbounds, map[string]any{
		"type":         "vless",
		"tag":          "[BAD] Poison SB",
		"server":       "bad-sb.example.com",
		"server_port":  443,
		"uuid":         uuid,
		"bogus_option": true,
	})
	sbPayload, _ := json.Marshal(map[string]any{"outbounds": sbOutbounds})

	subB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(sbPayload)
	}))
	t.Cleanup(subB.Close)

	var addB proto.SubsAddResult
	if err := r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subB.URL, Name: "mixed"}, &addB); err != nil {
		t.Fatalf("add sub B with 10 valid + 1 poisoned SB server failed: %v", err)
	}
	if addB.Servers != 10 {
		t.Fatalf("sub B surviving servers = %d, want 10", addB.Servers)
	}
	r.waitState("journal records skipped poisoned sing-box server", func(proto.State) bool {
		return r.journalHas(proto.LevelInfo, "Пропущено 1 — движок не поддерживает один из параметров сервера")
	})

	// 3. Subscription C (URI list): 2 valid Xray servers + 1 poisoned Xray server
	//    (VLESS xhttp security=none on public host, rejected by real xray 26 -test).
	subC := newSubServer(t,
		"vless://"+uuid+"@xc1.example.com:443?security=reality&sni=xc1.example.com&pbk="+pbk+"&sid=ab#[FR] Valid X1",
		"vless://"+uuid+"@xc2.example.com:443?security=tls&sni=xc2.example.com&type=xhttp&path=%2F#[SE] Valid X2",
		"vless://"+uuid+"@bad-xr.example.com:80?security=none&type=xhttp&path=%2F#[XX] Poison XR",
	)
	var addC proto.SubsAddResult
	if err := r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subC.URL, Name: "xrmix"}, &addC); err != nil {
		t.Fatalf("add sub C with 2 valid + 1 poisoned XR server failed: %v", err)
	}
	if addC.Servers != 2 {
		t.Fatalf("sub C surviving servers = %d, want 2", addC.Servers)
	}
	r.waitState("journal records skipped poisoned Xray server", func(proto.State) bool {
		return r.journalHas(proto.LevelInfo, "Пропущено 1 — сервер VLESS без шифрования")
	})

	// Verify Subscription A was NEVER touched (still 2 servers), B has 10, C has 2 -> 14 total.
	st := r.state()
	if len(st.Servers) != 14 {
		t.Fatalf("total servers = %d, want 14", len(st.Servers))
	}
	keepCount := 0
	for _, s := range st.Servers {
		if s.Sub == addA.ID {
			keepCount++
		}
		if strings.Contains(s.Host, "bad-") {
			t.Errorf("poisoned server leaked into profile: %+v", s)
		}
	}
	if keepCount != 2 {
		t.Errorf("sub A server count = %d, want 2 (must stay untouched)", keepCount)
	}

	// 4. Single bad server via subs.addLink returns a concrete translated Russian reason.
	err := r.longCall(proto.MethodSubsAddLink, proto.SubsAddLinkParams{
		Link: "vless://" + uuid + "@bad-one.example.com:80?security=none&type=xhttp&path=%2F#BadOne",
	}, nil)
	if codeOf(err) != proto.CodeInvalid || !strings.Contains(err.Error(), "Xray") {
		t.Errorf("subs.addLink rejected by real xray: %v", err)
	}

	// 5. Updating sub C when ALL its new servers fail real xray -test restores
	//    sub C's previous 2 servers and original UpdatedAt, leaving sub A & sub B untouched.
	var prevUpdatedAt *string
	for _, s := range st.Subs {
		if s.ID == addC.ID && s.UpdatedAt != nil {
			v := s.UpdatedAt.String()
			prevUpdatedAt = &v
		}
	}
	subC.set(0,
		"vless://"+uuid+"@allbad1.example.com:80?security=none&type=xhttp&path=%2F#[X1] Bad1",
		"vless://"+uuid+"@allbad2.example.com:80?security=none&type=xhttp&path=%2F#[X2] Bad2",
	)
	err = r.longCall(proto.MethodSubsUpdate, proto.SubsUpdateParams{ID: addC.ID}, nil)
	if codeOf(err) != proto.CodeFetchFailed || !strings.Contains(err.Error(), "Xray") {
		t.Errorf("update sub C with 0 surviving servers: %v", err)
	}
	st = r.state()
	if len(st.Servers) != 14 {
		t.Errorf("after failed sub C update, total servers = %d, want 14 (sub C restored)", len(st.Servers))
	}
	for _, s := range st.Subs {
		if s.ID == addC.ID {
			if prevUpdatedAt != nil && (s.UpdatedAt == nil || s.UpdatedAt.String() != *prevUpdatedAt) {
				t.Errorf("rollback overwrote UpdatedAt: got %v, want %s", s.UpdatedAt, *prevUpdatedAt)
			}
		}
	}
	subCCount := 0
	for _, s := range st.Servers {
		if s.Sub == addC.ID {
			subCCount++
		}
	}
	if subCCount != 2 {
		t.Errorf("sub C restored server count = %d, want 2", subCCount)
	}

	// 6. One subscription containing 10 valid servers + 2 poisoned servers
	//    (1 broken SS cipher caught by pre-check AND 1 broken Xray server caught
	//    by real xray -test) adds all 10 valid servers and skips both bad ones.
	var mixed12 []string
	for i := 1; i <= 5; i++ {
		mixed12 = append(mixed12, fmt.Sprintf("vless://%s@v%d.example.com:443?security=tls&sni=v%d.example.com#[V%02d] ValidSB%d", uuid, i, i, i, i))
	}
	for i := 6; i <= 10; i++ {
		mixed12 = append(mixed12, fmt.Sprintf("vless://%s@r%d.example.com:443?security=reality&sni=r%d.example.com&pbk=%s&sid=ab#[R%02d] ValidXR%d", uuid, i, i, pbk, i, i))
	}
	mixed12 = append(mixed12,
		"ss://cmM0OnB3@badss.example.com:8388#[B1] BadCipher",
		"vless://"+uuid+"@badxr2.example.com:80?security=none&type=xhttp&path=%2F#[B2] BadXray",
	)
	subD := newSubServer(t, mixed12...)
	var addD proto.SubsAddResult
	if err := r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subD.URL, Name: "tenplus2"}, &addD); err != nil {
		t.Fatalf("add sub D (10 valid + 2 bad): %v", err)
	}
	if addD.Servers != 10 {
		t.Fatalf("sub D surviving servers = %d, want 10", addD.Servers)
	}

	// Verify saved profile on disk has all 24 clean servers.
	prof, err := profile.Load(paths.ProfileFile())
	if err != nil {
		t.Fatal(err)
	}
	if len(prof.Servers) != 24 {
		t.Errorf("saved profile servers = %d, want 24", len(prof.Servers))
	}

	// 7. Xray tag fast-path: 10 valid + 1 bad Xray server should isolate in
	//    <= 3 xray -test calls (Phase 1 fail -> 1 tag-extracted remaining pass -> final verify),
	//    not O(log N) binary splits.
	xrayChecks.Store(0)
	var xr11 []string
	for i := 1; i <= 10; i++ {
		xr11 = append(xr11, fmt.Sprintf("vless://%s@xf%d.example.com:443?security=reality&sni=xf%d.example.com&pbk=%s&sid=ab#[F%02d] FastX%d", uuid, i, i, pbk, i, i))
	}
	xr11 = append(xr11, "vless://"+uuid+"@xfbad.example.com:80?security=none&type=xhttp&path=%2F#[FB] BadFastX")
	subE := newSubServer(t, xr11...)
	var addE proto.SubsAddResult
	if err := r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subE.URL, Name: "fastxr"}, &addE); err != nil {
		t.Fatalf("add sub E (10 valid + 1 bad xray): %v", err)
	}
	if addE.Servers != 10 {
		t.Fatalf("sub E surviving servers = %d, want 10", addE.Servers)
	}
	if n := xrayChecks.Load(); n > 3 {
		t.Errorf("xray tag fast-path took %d checks, want <= 3", n)
	}

	// 8. 20 all-broken sing-box servers are rejected cleanly without hanging and
	//    without touching any existing subscription.
	var bad20 []map[string]any
	for i := 1; i <= 20; i++ {
		bad20 = append(bad20, map[string]any{
			"type":         "vless",
			"tag":          fmt.Sprintf("[Z%02d] AllBad %d", i, i),
			"server":       fmt.Sprintf("z%d.example.com", i),
			"server_port":  443,
			"uuid":         uuid,
			"bogus_option": true,
		})
	}
	bad20Raw, _ := json.Marshal(map[string]any{"outbounds": bad20})
	subF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(bad20Raw)
	}))
	t.Cleanup(subF.Close)
	err = r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subF.URL, Name: "allbad"}, nil)
	if codeOf(err) != proto.CodeInvalid || !strings.Contains(err.Error(), "параметров сервера") {
		t.Errorf("20 all-broken sing-box servers: %v", err)
	}

	// 9. Auxiliary Xray outbound failure: when a server's __aux_* relay outbound
	//    fails real xray -test (e.g. unsupported XHTTP mode on the relay),
	//    matchXrayErrorServer isolates ONLY the owning server and keeps sibling servers.
	xrayAuxSub := `[
	  {
	    "remarks": "[OK] Good Xray",
	    "outbounds": [
	      {
	        "tag": "proxy",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "good-aux.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
	        "streamSettings": {"network": "raw", "security": "reality", "realitySettings": {"serverName": "good-aux.example.com", "fingerprint": "chrome", "publicKey": "` + pbk + `", "shortId": "ab"}}
	      }
	    ]
	  },
	  {
	    "remarks": "[AX] Bad Aux Relay",
	    "outbounds": [
	      {
	        "tag": "entry",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "owner-aux.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
	        "streamSettings": {"network": "raw", "security": "tls", "tlsSettings": {"serverName": "owner-aux.example.com"}, "sockopt": {"dialerProxy": "badrelay"}}
	      },
	      {
	        "tag": "badrelay",
	        "protocol": "vless",
	        "settings": {"vnext": [{"address": "relay-aux.example.com", "port": 443, "users": [{"id": "` + uuid + `", "encryption": "none"}]}]},
	        "streamSettings": {"network": "xhttp", "security": "tls", "tlsSettings": {"serverName": "relay-aux.example.com"}, "xhttpSettings": {"path": "/", "mode": "bogus"}}
	      }
	    ]
	  }
	]`
	xrayChecks.Store(0)
	subG := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, xrayAuxSub)
	}))
	t.Cleanup(subG.Close)
	var addG proto.SubsAddResult
	if err := r.longCall(proto.MethodSubsAdd, proto.SubsAddParams{URL: subG.URL, Name: "auxiso"}, &addG); err != nil {
		t.Fatalf("add sub G (1 valid + 1 bad aux relay): %v", err)
	}
	if addG.Servers != 1 {
		t.Fatalf("sub G surviving servers = %d, want 1", addG.Servers)
	}
	r.waitState("journal records skipped bad aux relay reason", func(proto.State) bool {
		return r.journalHas(proto.LevelInfo, "Пропущено 1 — неподдерживаемый режим XHTTP")
	})
}
