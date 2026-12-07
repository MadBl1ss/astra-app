package subs

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// validateHostPort rejects empty, malformed, stub (0.0.0.0, ::, port < 2),
// or out-of-range ports before configs ever reach sing-box or Xray.
func validateHostPort(host string, port int) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("битая ссылка")
	}
	if strings.ContainsAny(host, " \t\r\n/\\") {
		return errors.New("некорректный адрес сервера")
	}
	if host == "0.0.0.0" || host == "::" || port < 2 {
		// Panels put these in as notices ("App not supported", "limit
		// reached"), not as servers.
		return errors.New("заглушка вместо сервера")
	}
	if port > 65535 {
		return errors.New("некорректный порт сервера")
	}
	return nil
}

// isStandardUUID reports whether s is a canonical 36-char RFC 4122 UUID.
func isStandardUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// normalizeUUID checks a VLESS/VMess user id and maps non-standard strings
// using the exact RFC 4122 UUIDv5 (nil namespace) algorithm Xray uses, so
// sing-box and Xray always agree on the 16-byte user id.
func normalizeUUID(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("в ссылке нет идентификатора (UUID)")
	}
	if isStandardUUID(raw) {
		return strings.ToLower(raw), nil
	}
	h := sha1.New()
	var nilNS [16]byte
	h.Write(nilNS[:])
	h.Write([]byte(raw))
	sum := h.Sum(nil)
	sum[6] = (sum[6] & 0x0f) | 0x50 // version 5
	sum[8] = (sum[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16]), nil
}

// validateRealityPublicKey validates a 32-byte REALITY X25519 public key and
// normalizes padded or standard-alphabet base64 to raw URL-safe base64,
// which both sing-box 1.14 and Xray 26 require.
func validateRealityPublicKey(pbk string) (string, error) {
	pbk = strings.TrimSpace(pbk)
	if pbk == "" {
		return "", errors.New("в настройках REALITY не указан публичный ключ (pbk)")
	}
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding,
		base64.StdEncoding, base64.RawStdEncoding,
	} {
		if b, err := enc.DecodeString(pbk); err == nil && len(b) == 32 {
			return base64.RawURLEncoding.EncodeToString(b), nil
		}
	}
	return "", errors.New("некорректный публичный ключ REALITY (pbk)")
}

// validateRealityShortID validates a REALITY shortId: empty, or an even-length
// hex string of at most 16 characters (0..8 bytes), matching both sing-box and Xray.
func validateRealityShortID(sid string) (string, error) {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return "", nil
	}
	if len(sid) > 16 || len(sid)%2 != 0 {
		return "", errors.New("некорректный shortId для REALITY")
	}
	if _, err := hex.DecodeString(sid); err != nil {
		return "", errors.New("некорректный shortId для REALITY")
	}
	return strings.ToLower(sid), nil
}

// normalizeFingerprint returns a uTLS fingerprint accepted by the target
// engine, falling back to "chrome" instead of letting an unknown client
// fingerprint fail config validation.
func normalizeFingerprint(fp string, forXray bool) string {
	fp = strings.ToLower(strings.TrimSpace(fp))
	if fp == "" {
		return ""
	}
	switch fp {
	case "chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq",
		"random", "randomized":
		return fp
	case "randomizednoalpn":
		if forXray {
			return fp
		}
		return "chrome"
	case "chrome_psk":
		if !forXray {
			return fp
		}
		return "chrome"
	default:
		return "chrome"
	}
}

// normalizeSingBoxFlow cleans VLESS flow for sing-box, which only accepts
// "xtls-rprx-vision" over raw TCP with TLS/REALITY.
func normalizeSingBoxFlow(flow string, hasTransport, hasTLS bool) string {
	flow = strings.TrimSpace(flow)
	if flow == "" || strings.EqualFold(flow, "none") || hasTransport || !hasTLS {
		return ""
	}
	switch strings.ToLower(flow) {
	case "xtls-rprx-vision", "xtls-rprx-vision-udp443":
		return "xtls-rprx-vision"
	default:
		return ""
	}
}

// ssMethods lists Shadowsocks ciphers accepted by sing-box 1.14. Positive values
// are AEAD-2022 methods requiring exact base64 key lengths in bytes.
var ssMethods = map[string]int{
	"2022-blake3-aes-128-gcm":       16,
	"2022-blake3-aes-256-gcm":       32,
	"2022-blake3-chacha20-poly1305": 32,

	"aes-128-gcm":             0,
	"aes-192-gcm":             0,
	"aes-256-gcm":             0,
	"chacha20-ietf-poly1305":  0,
	"xchacha20-ietf-poly1305": 0,
	"none":                    0,

	// Stream ciphers still supported by sing-box 1.14.
	"aes-128-cfb":   0,
	"aes-192-cfb":   0,
	"aes-256-cfb":   0,
	"aes-128-ctr":   0,
	"aes-192-ctr":   0,
	"aes-256-ctr":   0,
	"chacha20-ietf": 0,
	"xchacha20":     0,
	"rc4-md5":       0,
}

// normalizeAndValidateSS canonicalizes known Shadowsocks method aliases,
// rejects unsupported/obsolete ciphers, verifies required passwords, and
// normalizes AEAD-2022 base64 keys to standard padded base64 (which sing-box
// 1.14 requires).
func normalizeAndValidateSS(method, password string) (string, string, error) {
	m := strings.ToLower(strings.TrimSpace(method))
	switch m {
	case "chacha20-poly1305", "aead_chacha20_poly1305":
		m = "chacha20-ietf-poly1305"
	case "aead_xchacha20_poly1305":
		m = "xchacha20-ietf-poly1305"
	case "aead_aes_128_gcm":
		m = "aes-128-gcm"
	case "aead_aes_256_gcm":
		m = "aes-256-gcm"
	case "plain", "dummy":
		m = "none"
	}
	keyLen, ok := ssMethods[m]
	if !ok {
		return "", "", errors.New("устаревший метод шифрования Shadowsocks")
	}
	if keyLen > 0 {
		parts := strings.Split(strings.TrimSpace(password), ":")
		if len(parts) == 0 || (len(parts) > 1 && m == "2022-blake3-chacha20-poly1305") {
			return "", "", errors.New("некорректный ключ Shadowsocks 2022")
		}
		norm := make([]string, len(parts))
		for i, part := range parts {
			b, err := decodeStrictB64(part)
			if err != nil || len(b) != keyLen {
				return "", "", errors.New("некорректный ключ Shadowsocks 2022")
			}
			norm[i] = base64.StdEncoding.EncodeToString(b)
		}
		return m, strings.Join(norm, ":"), nil
	}
	if m != "none" && strings.TrimSpace(password) == "" {
		return "", "", errors.New("в ссылке Shadowsocks не указан пароль")
	}
	return m, password, nil
}

// xraySSMethods lists Shadowsocks ciphers accepted by Xray 26. Positive values
// are AEAD-2022 methods requiring exact padded base64 key lengths in bytes.
var xraySSMethods = map[string]int{
	"2022-blake3-aes-128-gcm":       16,
	"2022-blake3-aes-256-gcm":       32,
	"2022-blake3-chacha20-poly1305": 32,

	"aes-128-gcm":             0,
	"aes-256-gcm":             0,
	"chacha20-poly1305":       0,
	"chacha20-ietf-poly1305":  0,
	"xchacha20-poly1305":      0,
	"xchacha20-ietf-poly1305": 0,
}

// normalizeAndValidateXraySS validates a Shadowsocks method and password for
// Xray 26, rejecting unsupported methods and empty passwords, and normalizing
// AEAD-2022 keys to standard padded base64 (which Xray 26 requires).
func normalizeAndValidateXraySS(method, password string) (string, string, error) {
	m := strings.ToLower(strings.TrimSpace(method))
	switch m {
	case "aead_aes_128_gcm":
		m = "aes-128-gcm"
	case "aead_aes_256_gcm":
		m = "aes-256-gcm"
	case "aead_chacha20_poly1305":
		m = "chacha20-ietf-poly1305"
	case "aead_xchacha20_poly1305":
		m = "xchacha20-ietf-poly1305"
	}
	keyLen, ok := xraySSMethods[m]
	if !ok {
		return "", "", errors.New("устаревший метод шифрования Shadowsocks")
	}
	if keyLen > 0 {
		raw := strings.TrimSpace(password)
		if raw == "" {
			return "", "", errors.New("некорректный ключ Shadowsocks 2022")
		}
		parts := strings.Split(raw, ":")
		if len(parts) > 1 && m == "2022-blake3-chacha20-poly1305" {
			return "", "", errors.New("некорректный ключ Shadowsocks 2022")
		}
		norm := make([]string, len(parts))
		for i, part := range parts {
			b, err := decodeStrictB64(part)
			if err != nil || len(b) != keyLen {
				return "", "", errors.New("некорректный ключ Shadowsocks 2022")
			}
			norm[i] = base64.StdEncoding.EncodeToString(b)
		}
		return m, strings.Join(norm, ":"), nil
	}
	if strings.TrimSpace(password) == "" {
		return "", "", errors.New("в ссылке Shadowsocks не указан пароль")
	}
	return m, password, nil
}

// validateXrayWGKey validates a 32-byte WireGuard key in either base64 or
// 64-char hex (both accepted by Xray 26) and encodes it in standard padded base64.
func validateXrayWGKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) == 64 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
			return base64.StdEncoding.EncodeToString(b), nil
		}
	}
	return validateWGKey(trimmed)
}

func decodeStrictB64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty")
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64")
}

// validateWGKey validates a 32-byte Curve25519 / pre-shared WireGuard key and
// encodes it in standard padded base64.
func validateWGKey(raw string) (string, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, " ", "+"))
	b, err := decodeStrictB64(raw)
	if err != nil || len(b) != 32 {
		return "", errors.New("некорректный ключ WireGuard")
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// parseWGCIDRs parses comma-separated IP or CIDR addresses for WireGuard,
// adding /32 or /128 when a panel omits the prefix length.
func parseWGCIDRs(raw string) ([]string, error) {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			pfx, err := netip.ParsePrefix(part)
			if err != nil {
				return nil, errors.New("некорректный адрес WireGuard")
			}
			out = append(out, pfx.String())
		} else {
			addr, err := netip.ParseAddr(part)
			if err != nil {
				return nil, errors.New("некорректный адрес WireGuard")
			}
			bits := 32
			if addr.Is6() {
				bits = 128
			}
			out = append(out, netip.PrefixFrom(addr, bits).String())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("в ссылке WireGuard не указан локальный адрес")
	}
	return out, nil
}

// parseWGReserved reads WireGuard reserved bytes from "1,2,3" or base64.
func parseWGReserved(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.Contains(raw, ",") {
		parts := strings.Split(raw, ",")
		if len(parts) != 3 {
			return nil, errors.New("некорректное поле reserved для WireGuard")
		}
		out := make([]int, 3)
		for i, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || n < 0 || n > 255 {
				return nil, errors.New("некорректное поле reserved для WireGuard")
			}
			out[i] = n
		}
		return out, nil
	}
	b, err := decodeStrictB64(strings.ReplaceAll(raw, " ", "+"))
	if err != nil || len(b) != 3 {
		return nil, errors.New("некорректное поле reserved для WireGuard")
	}
	return []int{int(b[0]), int(b[1]), int(b[2])}, nil
}

func validateTLSOpts(t *tlsOpts) error {
	if t == nil {
		return nil
	}
	if t.UTLS != nil && t.UTLS.Fingerprint != "" {
		t.UTLS.Fingerprint = normalizeFingerprint(t.UTLS.Fingerprint, false)
	}
	if t.Reality != nil && t.Reality.Enabled {
		pbk, err := validateRealityPublicKey(t.Reality.PublicKey)
		if err != nil {
			return err
		}
		sid, err := validateRealityShortID(t.Reality.ShortID)
		if err != nil {
			return err
		}
		t.Reality.PublicKey = pbk
		t.Reality.ShortID = sid
		if t.UTLS == nil || t.UTLS.Fingerprint == "" {
			t.UTLS = &utlsOpts{Enabled: true, Fingerprint: "chrome"}
		} else {
			t.UTLS.Enabled = true
		}
	}
	return nil
}

// validateOutbound checks and normalizes a structured sing-box outbound.
func validateOutbound(ob *outbound) error {
	if err := validateHostPort(ob.Server, ob.ServerPort); err != nil {
		return err
	}
	if err := validateTLSOpts(ob.TLS); err != nil {
		return err
	}
	switch ob.Type {
	case "vless":
		id, err := normalizeUUID(ob.UUID)
		if err != nil {
			return err
		}
		ob.UUID = id
		ob.Flow = normalizeSingBoxFlow(ob.Flow, ob.Transport != nil, ob.TLS != nil && ob.TLS.Enabled)
	case "vmess":
		id, err := normalizeUUID(ob.UUID)
		if err != nil {
			return err
		}
		ob.UUID = id
		ob.Security = normalizeVMessSecurity(ob.Security)
		if ob.AlterID < 0 {
			ob.AlterID = 0
		}
	case "trojan":
		if strings.TrimSpace(ob.Password) == "" {
			return errors.New("в ссылке Trojan не указан пароль")
		}
	case "shadowsocks":
		m, pw, err := normalizeAndValidateSS(ob.Method, ob.Password)
		if err != nil {
			return err
		}
		ob.Method = m
		ob.Password = pw
	case "hysteria2":
		if ob.Obfs != nil {
			if strings.EqualFold(ob.Obfs.Type, "none") || strings.TrimSpace(ob.Obfs.Type) == "" {
				ob.Obfs = nil
			} else if !strings.EqualFold(ob.Obfs.Type, "salamander") {
				return fmt.Errorf("неподдерживаемая обфускация Hysteria2 (%s)", ob.Obfs.Type)
			} else if strings.TrimSpace(ob.Obfs.Password) == "" {
				return errors.New("в настройках Hysteria2 не указан пароль обфускации")
			} else {
				ob.Obfs.Type = "salamander"
			}
		}
	case "tuic":
		id, err := normalizeUUID(ob.UUID)
		if err != nil {
			return err
		}
		ob.UUID = id
		ob.CongestionControl = normalizeTUICCongestion(ob.CongestionControl)
		ob.UDPRelayMode = normalizeTUICRelayMode(ob.UDPRelayMode)
	case "anytls":
		if strings.TrimSpace(ob.Password) == "" {
			return errors.New("в ссылке AnyTLS не указан пароль")
		}
		if ob.MinIdleSession < 0 {
			ob.MinIdleSession = 0
		}
	case "socks":
		// username and password are optional for SOCKS5.
	}
	return nil
}

func normalizeVMessSecurity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "auto":
		return "auto"
	case "aes-128-gcm", "chacha20-poly1305", "none", "zero", "aes-128-cfb":
		return strings.ToLower(strings.TrimSpace(s))
	default:
		return "auto"
	}
}

func normalizeTUICCongestion(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "cubic", "new_reno", "bbr":
		return strings.ToLower(strings.TrimSpace(c))
	case "":
		return ""
	default:
		return "bbr"
	}
}

func normalizeTUICRelayMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "native", "quic":
		return strings.ToLower(strings.TrimSpace(m))
	default:
		return ""
	}
}

// validateXrayOutbound checks host/port, credentials, protocol-specific keys,
// and REALITY/uTLS fields on an Xray outbound map (including nested XHTTP
// downloadSettings) before it is accepted into a profile.
func validateXrayOutbound(xob map[string]any, host string, port int) error {
	if err := validateHostPort(host, port); err != nil {
		return err
	}
	protoName, _ := xob["protocol"].(string)
	switch strings.ToLower(protoName) {
	case "vless", "vmess":
		if id := xrayFirstVnextUserID(xob); strings.TrimSpace(id) == "" {
			return errors.New("в ссылке нет идентификатора (UUID)")
		}
	case "trojan":
		if pw := xrayFirstServerPassword(xob); strings.TrimSpace(pw) == "" {
			return errors.New("в ссылке Trojan не указан пароль")
		}
	case "shadowsocks":
		settings, _ := xob["settings"].(map[string]any)
		srvs := mapSliceField(settings, "servers")
		if len(srvs) == 0 {
			return errors.New("в конфиге Xray нет адреса сервера")
		}
		for _, srv := range srvs {
			m, pw, err := normalizeAndValidateXraySS(stringField(srv, "method"), stringField(srv, "password"))
			if err != nil {
				return err
			}
			srv["method"] = m
			srv["password"] = pw
		}
	case "wireguard":
		settings, _ := xob["settings"].(map[string]any)
		if settings == nil {
			return errors.New("в конфиге Xray нет настроек сервера")
		}
		secKey, err := validateXrayWGKey(stringField(settings, "secretKey"))
		if err != nil {
			return err
		}
		settings["secretKey"] = secKey
		if addrList := stringSliceField(settings, "address"); len(addrList) > 0 {
			addrs, err := parseWGCIDRs(strings.Join(addrList, ","))
			if err != nil {
				return err
			}
			settings["address"] = addrs
		}
		if rawRes, hasRes := settings["reserved"]; hasRes && rawRes != nil {
			res, err := parseWGReservedAny(rawRes)
			if err != nil {
				return err
			}
			if len(res) == 3 {
				settings["reserved"] = res
			} else {
				delete(settings, "reserved")
			}
		}
		peers := mapSliceField(settings, "peers")
		if len(peers) == 0 {
			return errors.New("в конфиге WireGuard нет пира")
		}
		for _, peer := range peers {
			ep := strings.TrimSpace(stringField(peer, "endpoint"))
			ph, ppStr, err := net.SplitHostPort(ep)
			if err != nil {
				return errors.New("некорректный endpoint WireGuard")
			}
			pp, err := strconv.Atoi(ppStr)
			if err != nil {
				return errors.New("некорректный порт WireGuard")
			}
			if err := validateHostPort(ph, pp); err != nil {
				return err
			}
			pubKey, err := validateXrayWGKey(stringField(peer, "publicKey"))
			if err != nil {
				return err
			}
			peer["publicKey"] = pubKey
			if rawPSK := strings.TrimSpace(stringField(peer, "preSharedKey")); rawPSK != "" {
				psk, err := validateXrayWGKey(rawPSK)
				if err != nil {
					return err
				}
				peer["preSharedKey"] = psk
			}
		}
	}
	ss, _ := xob["streamSettings"].(map[string]any)
	if ss == nil {
		return nil
	}
	return validateXrayStreamSettings(ss, 0)
}

func validateXrayStreamSettings(ss map[string]any, depth int) error {
	if ss == nil || depth > 4 {
		return nil
	}
	if sec, _ := ss["security"].(string); strings.EqualFold(sec, "reality") {
		rs, _ := ss["realitySettings"].(map[string]any)
		if rs == nil {
			return errors.New("в настройках REALITY не указан публичный ключ (pbk)")
		}
		// Xray 25+ accepts "password" as an alias for "publicKey" in realitySettings.
		pbk, _ := rs["publicKey"].(string)
		pw, _ := rs["password"].(string)
		hasPBK := strings.TrimSpace(pbk) != ""
		hasPW := strings.TrimSpace(pw) != ""
		if !hasPBK && !hasPW {
			return errors.New("в настройках REALITY не указан публичный ключ (pbk)")
		}
		if hasPBK {
			normPBK, err := validateRealityPublicKey(pbk)
			if err != nil {
				return err
			}
			rs["publicKey"] = normPBK
		}
		if hasPW {
			normPW, err := validateRealityPublicKey(pw)
			if err != nil {
				return err
			}
			rs["password"] = normPW
		}
		sid, _ := rs["shortId"].(string)
		normSID, err := validateRealityShortID(sid)
		if err != nil {
			return err
		}
		rs["shortId"] = normSID
		fp, _ := rs["fingerprint"].(string)
		if fp == "" {
			rs["fingerprint"] = "chrome"
		} else {
			rs["fingerprint"] = normalizeFingerprint(fp, true)
		}
	}
	if ts, _ := ss["tlsSettings"].(map[string]any); ts != nil {
		if fp, _ := ts["fingerprint"].(string); fp != "" {
			ts["fingerprint"] = normalizeFingerprint(fp, true)
		}
	}
	// Validate nested downloadSettings inside xhttpSettings.extra / splithttpSettings.extra.
	for _, key := range []string{"xhttpSettings", "splithttpSettings"} {
		xs, _ := ss[key].(map[string]any)
		if xs == nil {
			continue
		}
		ex, _ := xs["extra"].(map[string]any)
		if ex == nil {
			continue
		}
		if dl, _ := ex["downloadSettings"].(map[string]any); dl != nil {
			if err := validateXrayStreamSettings(dl, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func xrayFirstVnextUserID(xob map[string]any) string {
	settings, _ := xob["settings"].(map[string]any)
	vnext, _ := settings["vnext"].([]any)
	if len(vnext) == 0 {
		return ""
	}
	first, _ := vnext[0].(map[string]any)
	users, _ := first["users"].([]any)
	if len(users) == 0 {
		return ""
	}
	u0, _ := users[0].(map[string]any)
	id, _ := u0["id"].(string)
	return id
}

func xrayFirstServerPassword(xob map[string]any) string {
	settings, _ := xob["settings"].(map[string]any)
	servers, _ := settings["servers"].([]any)
	if len(servers) == 0 {
		return ""
	}
	first, _ := servers[0].(map[string]any)
	pw, _ := first["password"].(string)
	return pw
}
