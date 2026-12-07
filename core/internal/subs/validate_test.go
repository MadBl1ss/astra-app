package subs

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestPreValidationRejectsBadAndNormalizesGood(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	const validPBK = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const paddedStdPBK = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

	// Invalid links that must be caught by cheap pre-validation with clear Russian reasons.
	badCases := []struct {
		name       string
		link       string
		wantSubstr string
	}{
		{"port over 65535", "vless://" + uuid + "@a.example.com:70000?security=tls#BadPort", "порт"},
		{"port 1 stub", "vless://" + uuid + "@a.example.com:1?security=tls#Stub", "заглушка"},
		{"ipv6 unspecified stub", "vless://" + uuid + "@[::]:443?security=tls#Stub6", "заглушка"},
		{"empty vless uuid", "vless://@a.example.com:443?security=tls#NoID", "UUID"},
		{"missing reality pbk", "vless://" + uuid + "@a.example.com:443?security=reality&sni=a.com#NoPBK", "pbk"},
		{"short reality pbk", "vless://" + uuid + "@a.example.com:443?security=reality&sni=a.com&pbk=short#BadPBK", "pbk"},
		{"odd reality sid", "vless://" + uuid + "@a.example.com:443?security=reality&sni=a.com&pbk=" + validPBK + "&sid=abc#OddSID", "shortId"},
		{"too long reality sid", "vless://" + uuid + "@a.example.com:443?security=reality&sni=a.com&pbk=" + validPBK + "&sid=0123456789abcdef00#LongSID", "shortId"},
		{"non-hex reality sid", "vless://" + uuid + "@a.example.com:443?security=reality&sni=a.com&pbk=" + validPBK + "&sid=zz#NonHexSID", "shortId"},
		{"unsupported ss cipher", "ss://" + base64.StdEncoding.EncodeToString([]byte("camellia-256-cfb:pw")) + "@a.example.com:8388#OldSS", "шифрования Shadowsocks"},
		{"unsupported ss rc4", "ss://" + base64.StdEncoding.EncodeToString([]byte("rc4:pw")) + "@a.example.com:8388#RC4", "шифрования Shadowsocks"},
		{"bad ss2022 key length", "ss://2022-blake3-aes-128-gcm:notvalidkey@a.example.com:8388#Bad2022", "Shadowsocks 2022"},
		{"hy2 salamander empty pw", "hy2://pw@a.example.com:443?sni=a.example.com&obfs=salamander#NoObfsPw", "обфускации"},
		{"hy2 unknown obfs", "hy2://pw@a.example.com:443?sni=a.example.com&obfs=weird&obfs-password=x#WeirdObfs", "обфускация"},
	}

	for _, tc := range badCases {
		for _, useXray := range []bool{false, true} {
			got, skipped := ParseLinks([]string{tc.link}, "p", ReservedTags(), useXray)
			if len(got) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0].Reason, tc.wantSubstr) {
				t.Errorf("%s (useXray=%v): got=%d skipped=%+v, want reason containing %q",
					tc.name, useXray, len(got), skipped, tc.wantSubstr)
			}
		}
	}

	// Valid normalizations that must succeed cleanly.
	goodLinks := []string{
		// Non-UUID VLESS id normalized to RFC 4122 UUIDv5 on sing-box.
		"vless://my-custom-string@u.example.com:443?security=tls&sni=u.example.com&fp=unknown_browser&flow=xtls-rprx-vision-udp443#A",
		// Padded base64 REALITY pbk auto-normalized to raw base64url + uppercase SID lowercased.
		"vless://" + uuid + "@r.example.com:443?security=reality&sni=r.example.com&pbk=" + paddedStdPBK + "&sid=AB12&fp=bogus#B",
		// Shadowsocks chacha20-poly1305 alias -> chacha20-ietf-poly1305, percent-encoded base64 userinfo.
		"ss://" + strings.ReplaceAll(base64.StdEncoding.EncodeToString([]byte("chacha20-poly1305:secret")), "=", "%3D") + "@s.example.com:8388#C",
		// Shadowsocks plain -> none.
		"ss://" + base64.StdEncoding.EncodeToString([]byte("plain:x")) + "@s2.example.com:8388#D",
		// Shadowsocks 2022 valid multi-user 16-byte keys.
		"ss://2022-blake3-aes-128-gcm:AAAAAAAAAAAAAAAAAAAAAA%3D%3D%3AAAAAAAAAAAAAAAAAAAAAAA%3D%3D@s3.example.com:8388#E",
		// Hysteria2 invalid hop_interval is dropped safely instead of breaking sing-box.
		"hy2://pw@h.example.com:443?sni=h.example.com&mport=20000-20010&mportHopInt=garbage#F",
	}

	got, skipped := ParseLinks(goodLinks, "n", ReservedTags(), false)
	if len(skipped) != 0 || len(got) != len(goodLinks) {
		t.Fatalf("good links: got=%d skipped=%+v", len(got), skipped)
	}
	byID := map[string]Server{}
	for _, s := range got {
		byID[s.ID] = s
	}

	// Check non-UUID -> standard UUIDv5, unknown fp -> chrome, flow -udp443 -> vision.
	var obA map[string]any
	_ = json.Unmarshal(byID["n-A"].Outbound, &obA)
	if id, _ := obA["uuid"].(string); !isStandardUUID(id) {
		t.Errorf("non-UUID not normalized: %q", id)
	}
	if obA["flow"] != "xtls-rprx-vision" {
		t.Errorf("flow not normalized for sing-box: %v", obA["flow"])
	}
	if !strings.Contains(string(byID["n-A"].Outbound), `"fingerprint":"chrome"`) {
		t.Errorf("unknown fp not normalized to chrome: %s", byID["n-A"].Outbound)
	}

	// Check padded REALITY pbk -> raw base64url, SID lowercased, unknown fp -> chrome.
	if !strings.Contains(string(byID["n-B"].Outbound), `"public_key":"`+validPBK+`"`) ||
		!strings.Contains(string(byID["n-B"].Outbound), `"short_id":"ab12"`) ||
		!strings.Contains(string(byID["n-B"].Outbound), `"fingerprint":"chrome"`) {
		t.Errorf("reality normalization failed: %s", byID["n-B"].Outbound)
	}

	// Check SS method alias & percent-encoded base64 userinfo.
	if !strings.Contains(string(byID["n-C"].Outbound), `"method":"chacha20-ietf-poly1305"`) {
		t.Errorf("ss alias normalization failed: %s", byID["n-C"].Outbound)
	}
	if !strings.Contains(string(byID["n-D"].Outbound), `"method":"none"`) {
		t.Errorf("ss plain->none normalization failed: %s", byID["n-D"].Outbound)
	}
	// Check invalid hop_interval dropped.
	if strings.Contains(string(byID["n-F"].Outbound), `"hop_interval"`) {
		t.Errorf("invalid hop_interval should be omitted: %s", byID["n-F"].Outbound)
	}
}

func TestPreValidationEdgeCasesAndRealEngineCheck(t *testing.T) {
	const uuid = "11111111-1111-4111-8111-111111111111"
	// 16 bytes with bytes that produce '+' and '/' in StdEncoding and '-' and '_' in URLEncoding.
	keyBytes := []byte{251, 255, 254, 253, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	stdKey := base64.StdEncoding.EncodeToString(keyBytes)
	rawURLKey := base64.RawURLEncoding.EncodeToString(keyBytes)
	unpaddedStdKey := base64.RawStdEncoding.EncodeToString(keyBytes)

	// Empty password on non-none SS cipher must be rejected in pre-validation.
	badSS := "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:")) + "@a.example.com:8388#EmptyPW"
	if got, skipped := ParseLinks([]string{badSS}, "p", ReservedTags(), false); len(got) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "пароль") {
		t.Errorf("empty SS password: got=%d skipped=%+v", len(got), skipped)
	}
	// Non-object extra on XHTTP must be rejected.
	badExtra := "vless://" + uuid + "@a.example.com:443?security=tls&sni=a.example.com&type=xhttp&extra=123#BadExtra"
	if got, skipped := ParseLinks([]string{badExtra}, "p", ReservedTags(), true); len(got) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "extra") {
		t.Errorf("non-object xhttp extra: got=%d skipped=%+v", len(got), skipped)
	}
	// Shadowsocks 2022 ChaCha20 multi-key (EIH) is rejected by both sing-box 1.14 and Xray 26.
	key32 := base64.StdEncoding.EncodeToString(make([]byte, 32))
	badMultiChaCha := "ss://2022-blake3-chacha20-poly1305:" + key32 + ":" + key32 + "@a.example.com:8388#BadMultiChaCha"
	if got, skipped := ParseLinks([]string{badMultiChaCha}, "p", ReservedTags(), false); len(got) != 0 || len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "Shadowsocks 2022") {
		t.Errorf("ss2022 chacha multi-key: got=%d skipped=%+v", len(got), skipped)
	}

	// Valid edge cases:
	// - SS 2022 unpadded & raw URL-safe base64 keys -> normalized to standard padded base64.
	// - SS AEAD_* method aliases -> normalized for sing-box.
	// - SS method=none with empty password -> accepted.
	// - Legacy percent-encoded base64 SS link -> accepted.
	// - VLESS uppercase encryption=NONE -> accepted on sing-box.
	// - Hysteria2 obfs_password alias, slash-separated mport, upmbps=1gbps -> accepted.
	// - SOCKS5 with percent-encoded colon in username -> preserves colon inside username.
	legacyEscaped := strings.ReplaceAll(base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pw@leg.example.com:8388")), "=", "%3D")
	goodLinks := []string{
		"ss://2022-blake3-aes-128-gcm:" + rawURLKey + "@s1.example.com:8388#[A1] RawURL2022",
		"ss://2022-blake3-aes-128-gcm:" + unpaddedStdKey + "@s2.example.com:8388#[A2] Unpadded2022",
		"ss://" + base64.StdEncoding.EncodeToString([]byte("none:")) + "@s3.example.com:8388#[A3] NoneEmptyPW",
		"ss://" + legacyEscaped + "#[A4] LegacyEscaped",
		"vless://" + uuid + "@v.example.com:443?security=tls&sni=v.example.com&encryption=NONE#[A5] UpperNone",
		"hy2://pw@h.example.com:443?sni=h.example.com&obfs=salamander&obfs_password=opw&mport=20000-20010/8443&upmbps=1gbps#[A6] Hy2Alias",
		"socks5://u%3A1:p%3A2@sk.example.com:1080#[A7] SocksColon",
		"ss://" + base64.StdEncoding.EncodeToString([]byte("AEAD_AES_128_GCM:pw")) + "@s4.example.com:8388#[A8] AEADAlias",
	}
	got, skipped := ParseLinks(goodLinks, "e", ReservedTags(), false)
	if len(skipped) != 0 || len(got) != len(goodLinks) {
		t.Fatalf("edge links: got=%d skipped=%+v", len(got), skipped)
	}
	byID := map[string]Server{}
	for _, s := range got {
		byID[s.ID] = s
	}
	for _, id := range []string{"e-A1", "e-A2"} {
		if !strings.Contains(string(byID[id].Outbound), `"password":"`+stdKey+`"`) {
			t.Errorf("%s: SS 2022 key not normalized to std padded base64 (%s): %s", id, stdKey, byID[id].Outbound)
		}
	}
	if !strings.Contains(string(byID["e-A6"].Outbound), `"password":"opw"`) ||
		!strings.Contains(string(byID["e-A6"].Outbound), `"up_mbps":1000`) ||
		!strings.Contains(string(byID["e-A6"].Outbound), `"8443:8443"`) {
		t.Errorf("hy2 alias: %s", byID["e-A6"].Outbound)
	}
	if !strings.Contains(string(byID["e-A7"].Outbound), `"username":"u:1"`) ||
		!strings.Contains(string(byID["e-A7"].Outbound), `"password":"p:2"`) {
		t.Errorf("socks5 escaped colon: %s", byID["e-A7"].Outbound)
	}
	if !strings.Contains(string(byID["e-A8"].Outbound), `"method":"aes-128-gcm"`) {
		t.Errorf("ss AEAD_AES_128_GCM alias: %s", byID["e-A8"].Outbound)
	}
	validateServersAgainstRealEngines(t, got)
}
