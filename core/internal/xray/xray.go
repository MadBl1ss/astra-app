// Package xray builds the config of the Xray helper.
//
// Some servers only work through Xray-core, so xray runs next to sing-box.
// sing-box keeps the TUN and the routing; each such server becomes a local
// SOCKS port in xray.json, and in config.json a socks outbound with the
// server's tag points at that port.
//
// Two kinds go to Xray:
//   - REALITY: sing-box introduces itself to the server as Xray 1.8.1, and
//     panels that set a minimum client version reject it ("reality
//     verification failed");
//   - XHTTP, which sing-box does not implement at all.
//
// Without the xray binary the parser falls back to what sing-box can do alone.
package xray

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"strelka/internal/runx"
)

// BasePort is where the local SOCKS ports start. The old tray used 17100 and
// up; a different range lets the two run side by side during development and
// while a user moves over, without one taking the ports the other's Xray is
// about to bind.
const BasePort = 17400

// ProbeBasePort is where the ports of the server test's own Xray start. It
// may run while the VPN's helper starts up, so the two never share a port.
const ProbeBasePort = 27400

// NeedsGRPC reports whether a gRPC transport uses Xray-specific options that
// sing-box does not implement:
//   - a serviceName starting with "/" or containing "|" (Xray's custom gRPC
//     service/stream path syntax; sing-box URL-escapes "/" and always appends "/Tun");
//   - multi mode ("multiMode": true, which uses /TunMulti instead of /Tun);
//   - a custom HTTP/2 :authority header distinct from SNI.
func NeedsGRPC(serviceName, mode, authority, sni string) bool {
	sn := strings.TrimSpace(serviceName)
	if strings.HasPrefix(sn, "/") || strings.Contains(sn, "|") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(mode), "multi") {
		return true
	}
	auth := strings.TrimSpace(authority)
	return auth != "" && !strings.EqualFold(auth, strings.TrimSpace(sni))
}

// Needs tells whether a vless/trojan link must go through Xray.
func Needs(q url.Values) bool {
	switch strings.ToLower(strings.TrimSpace(q.Get("type"))) {
	case "http", "h2":
		// Xray 26+ removed legacy HTTP/2 transport in favor of XHTTP;
		// sing-box still implements it (including with REALITY).
		return false
	case "xhttp", "splithttp", "kcp":
		return true
	case "grpc":
		if NeedsGRPC(q.Get("serviceName"), q.Get("mode"), q.Get("authority"), q.Get("sni")) {
			return true
		}
	case "", "tcp", "raw":
		if strings.EqualFold(strings.TrimSpace(q.Get("headerType")), "http") {
			return true // TCP HTTP header masquerading: Xray only
		}
	}
	if e := strings.TrimSpace(q.Get("encryption")); e != "" && !strings.EqualFold(e, "none") {
		return true // VLESS post-quantum encryption: Xray only
	}
	if fm := strings.TrimSpace(q.Get("fm")); strings.HasPrefix(fm, "{") && json.Valid([]byte(fm)) {
		return true // Xray finalmask (e.g. TLS ClientHello fragmentation)
	}
	return strings.EqualFold(strings.TrimSpace(q.Get("security")), "reality")
}

// NeedsVMess reports whether a VMess server's transport or security requires
// Xray rather than sing-box.
func NeedsVMess(network, headerType, security string) bool {
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "http", "h2":
		return false
	case "xhttp", "splithttp", "kcp":
		return true
	case "", "tcp", "raw":
		if strings.EqualFold(strings.TrimSpace(headerType), "http") {
			return true
		}
	}
	return strings.EqualFold(strings.TrimSpace(security), "reality")
}

// SplitLink parses a URL-shaped share link and checks it names a server.
// The display fragment after "#" is split off before url.Parse so unencoded
// spaces or stray "%" signs in server names do not break parsing.
func SplitLink(link string) (*url.URL, string, int, error) {
	link = strings.NewReplacer("\uFEFF", "", "\u200B", "", "\u200C", "", "\u200D", "", "\u2060", "").Replace(link)
	link = strings.TrimSpace(link)
	rawBase, rawFrag, hasFrag := strings.Cut(link, "#")
	u, err := url.Parse(rawBase)
	if err != nil || u.User == nil || u.Hostname() == "" {
		return nil, "", 0, errors.New("битая ссылка")
	}
	if hasFrag {
		if name, err := url.PathUnescape(rawFrag); err == nil {
			u.Fragment = name
		} else {
			u.Fragment = rawFrag
		}
	}
	var port int
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil {
			return nil, "", 0, errors.New("ссылка без порта")
		}
	} else {
		// Default to 443 when a provider omits the port on TLS-based schemes,
		// unless a trailing colon left an empty/malformed port.
		if strings.HasSuffix(u.Host, ":") {
			return nil, "", 0, errors.New("ссылка без порта")
		}
		switch strings.ToLower(u.Scheme) {
		case "vless", "trojan", "hysteria2", "hy2", "tuic", "anytls":
			port = 443
		default:
			return nil, "", 0, errors.New("ссылка без порта")
		}
	}
	return u, u.Hostname(), port, nil
}

// Outbound builds the Xray outbound for a vless:// or trojan:// link, without
// a tag, and returns the server's display name. Xray reads these links'
// parameters natively, so this is mostly renaming.
func Outbound(link string) (map[string]any, string, error) {
	u, host, port, err := SplitLink(link)
	if err != nil {
		return nil, "", err
	}
	q := u.Query()
	scheme := strings.ToLower(u.Scheme)

	ob := map[string]any{"protocol": scheme}
	switch scheme {
	case "vless":
		enc := strings.TrimSpace(q.Get("encryption"))
		if enc == "" || strings.EqualFold(enc, "none") {
			enc = "none"
		}
		user := map[string]any{"id": u.User.Username(), "encryption": enc}
		if f := NormalizeFlow(q.Get("flow"), q.Get("type"), q.Get("security"), enc); f != "" {
			user["flow"] = f
		}
		ob["settings"] = map[string]any{"vnext": []any{map[string]any{
			"address": host, "port": port, "users": []any{user},
		}}}
	case "trojan":
		pass := u.User.Username()
		if p, ok := u.User.Password(); ok {
			pass += ":" + p
		}
		ob["settings"] = map[string]any{"servers": []any{map[string]any{
			"address": host, "port": port, "password": pass,
		}}}
	default:
		return nil, "", fmt.Errorf("протокол %s не поддерживается", scheme)
	}

	ss, err := stream(q, scheme)
	if err != nil {
		return nil, "", err
	}
	ob["streamSettings"] = ss
	return ob, u.Fragment, nil
}

// VMessParams carries parsed VMess fields for building an Xray outbound.
type VMessParams struct {
	Host          string
	Port          int
	UUID          string
	AlterID       int
	Security      string // cipher: auto, aes-128-gcm, chacha20-poly1305, none, zero
	Network       string
	HeaderType    string
	Path          string
	HostHeader    string
	ServiceName   string
	Mode          string
	Authority     string
	Seed          string
	Extra         string
	TLS           string // "", "none", "tls", "reality"
	SNI           string
	ALPN          string
	Fingerprint   string
	AllowInsecure bool
	PublicKey     string
	ShortID       string
	SpiderX       string
}

// VMessOutbound builds an Xray VMess outbound without a tag.
func VMessOutbound(p VMessParams) (map[string]any, error) {
	user := map[string]any{
		"id":       p.UUID,
		"security": orDefault(p.Security, "auto"),
	}
	if p.AlterID > 0 {
		user["alterId"] = p.AlterID
	}
	q := url.Values{}
	if p.Network != "" {
		q.Set("type", p.Network)
	}
	if p.HeaderType != "" {
		q.Set("headerType", p.HeaderType)
	}
	if p.Path != "" {
		q.Set("path", p.Path)
	}
	if p.HostHeader != "" {
		q.Set("host", p.HostHeader)
	}
	if p.ServiceName != "" {
		q.Set("serviceName", p.ServiceName)
	}
	if p.Mode != "" {
		q.Set("mode", p.Mode)
	}
	if p.Authority != "" {
		q.Set("authority", p.Authority)
	}
	if p.Seed != "" {
		q.Set("seed", p.Seed)
	}
	if p.Extra != "" {
		q.Set("extra", p.Extra)
	}
	if p.TLS != "" {
		q.Set("security", p.TLS)
	}
	if p.SNI != "" {
		q.Set("sni", p.SNI)
	}
	if p.ALPN != "" {
		q.Set("alpn", p.ALPN)
	}
	if p.Fingerprint != "" {
		q.Set("fp", p.Fingerprint)
	}
	if p.AllowInsecure {
		q.Set("allowInsecure", "1")
	}
	if p.PublicKey != "" {
		q.Set("pbk", p.PublicKey)
	}
	if p.ShortID != "" {
		q.Set("sid", p.ShortID)
	}
	if p.SpiderX != "" {
		q.Set("spx", p.SpiderX)
	}
	ss, err := stream(q, "vmess")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"protocol": "vmess",
		"settings": map[string]any{"vnext": []any{map[string]any{
			"address": p.Host,
			"port":    p.Port,
			"users":   []any{user},
		}}},
		"streamSettings": ss,
	}, nil
}

func stream(q url.Values, scheme string) (map[string]any, error) {
	ss := map[string]any{}

	network := strings.ToLower(q.Get("type"))
	switch network {
	case "", "tcp", "raw":
		network = "raw"
		if strings.EqualFold(q.Get("headerType"), "http") {
			paths := splitCSV(q.Get("path"))
			if len(paths) == 0 {
				paths = []string{"/"}
			}
			req := map[string]any{"path": paths}
			if h := splitCSV(q.Get("host")); len(h) > 0 {
				req["headers"] = map[string]any{"Host": h}
			}
			ss["rawSettings"] = map[string]any{"header": map[string]any{"type": "http", "request": req}}
		}
	case "ws":
		ws := map[string]any{"path": orDefault(q.Get("path"), "/"), "host": q.Get("host")}
		if hdr := q.Get("headers"); hdr != "" {
			var m map[string]string
			if json.Unmarshal([]byte(hdr), &m) == nil && len(m) > 0 {
				ws["headers"] = m
			}
		}
		ss["wsSettings"] = ws
	case "httpupgrade":
		ss["httpupgradeSettings"] = map[string]any{"path": orDefault(q.Get("path"), "/"), "host": q.Get("host")}
	case "grpc":
		gs := map[string]any{"serviceName": q.Get("serviceName"), "multiMode": strings.EqualFold(strings.TrimSpace(q.Get("mode")), "multi")}
		if auth := q.Get("authority"); auth != "" {
			gs["authority"] = auth
		}
		ss["grpcSettings"] = gs
	case "xhttp", "splithttp":
		network = "xhttp"
		xs := map[string]any{"path": orDefault(q.Get("path"), "/"), "host": q.Get("host"), "mode": orDefault(q.Get("mode"), "auto")}
		if extra := strings.TrimSpace(q.Get("extra")); extra != "" {
			cleaned, err := sanitizeXHTTPExtra(extra)
			if err != nil {
				return nil, err
			}
			xs["extra"] = cleaned
		}
		ss["xhttpSettings"] = xs
	case "kcp":
		ks := map[string]any{}
		if seed := q.Get("seed"); seed != "" {
			ks["seed"] = seed
		}
		if ht := q.Get("headerType"); ht != "" && !strings.EqualFold(ht, "none") {
			ks["header"] = map[string]any{"type": ht}
		}
		ss["kcpSettings"] = ks
	default:
		return nil, fmt.Errorf("транспорт %s не поддерживается", network)
	}
	ss["network"] = network

	sec := strings.ToLower(q.Get("security"))
	if scheme == "trojan" && sec == "" {
		sec = "tls"
	}
	switch sec {
	case "reality":
		rs := map[string]any{
			"serverName":  q.Get("sni"),
			"fingerprint": NormalizeFingerprint(orDefault(q.Get("fp"), "chrome")),
			"publicKey":   normalizeKeyIf32(orDefault(q.Get("pbk"), q.Get("password"))),
			"shortId":     strings.TrimSpace(q.Get("sid")),
		}
		if v := q.Get("spx"); v != "" {
			rs["spiderX"] = v
		}
		if v := q.Get("pqv"); v != "" {
			rs["mldsa65Verify"] = v
		}
		ss["security"] = "reality"
		ss["realitySettings"] = rs
	case "tls":
		ts := map[string]any{"serverName": q.Get("sni")}
		if v := q.Get("fp"); v != "" {
			ts["fingerprint"] = NormalizeFingerprint(v)
		}
		if alpn := splitCSV(q.Get("alpn")); len(alpn) > 0 {
			ts["alpn"] = alpn
		}
		// Xray 26+ removed allowInsecure and rejects configs that set it to true;
		// instead support its replacements pinnedPeerCertSha256 (pcs) and
		// verifyPeerCertByName (vcn).
		if pcs := strings.TrimSpace(q.Get("pcs")); pcs != "" {
			ts["pinnedPeerCertSha256"] = pcs
		}
		if vcn := strings.TrimSpace(q.Get("vcn")); vcn != "" {
			ts["verifyPeerCertByName"] = vcn
		}
		ss["security"] = "tls"
		ss["tlsSettings"] = ts
	case "", "none":
		ss["security"] = "none"
	default:
		return nil, fmt.Errorf("защита %s не поддерживается", sec)
	}

	// "fm" carries Xray's finalmask JSON object as is, e.g. TLS ClientHello
	// fragmenting for servers that DPI otherwise cuts off.
	if fm := strings.TrimSpace(q.Get("fm")); strings.HasPrefix(fm, "{") && json.Valid([]byte(fm)) {
		ss["finalmask"] = json.RawMessage(fm)
	}
	return ss, nil
}

// Server is one server handled by Xray: its outbound (tag included), optional
// auxiliary outbounds referenced via dialerProxy (e.g. a fragment freedom
// outbound), and the local port sing-box reaches it on.
type Server struct {
	Tag      string
	Port     int
	Outbound json.RawMessage
	Extra    []json.RawMessage
}

// Build lays out xray.json: one SOCKS inbound per server on 127.0.0.1, each
// routed to its own outbound. The log goes to stderr, where the daemon reads
// it like sing-box's.
func Build(servers []Server) ([]byte, error) {
	inbounds, outbounds, rules := []any{}, []any{}, []any{}
	for _, s := range servers {
		in := "in-" + s.Tag
		inbounds = append(inbounds, map[string]any{
			"tag": in, "listen": "127.0.0.1", "port": s.Port, "protocol": "socks",
			"settings": map[string]any{"udp": true, "ip": "127.0.0.1"},
		})
		outbounds = append(outbounds, s.Outbound)
		for _, extra := range s.Extra {
			outbounds = append(outbounds, extra)
		}
		rules = append(rules, map[string]any{"type": "field", "inboundTag": []string{in}, "outboundTag": s.Tag})
	}
	outbounds = append(outbounds, map[string]any{"tag": "direct", "protocol": "freedom"})
	cfg := map[string]any{
		"log":       map[string]any{"loglevel": "warning", "access": "none"},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing":   map[string]any{"rules": rules},
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// SocksTo is the sing-box side of an Xray server.
func SocksTo(tag string, port int) map[string]any {
	return map[string]any{"type": "socks", "tag": tag, "server": "127.0.0.1", "server_port": port, "version": "5"}
}

// AssignPorts gives every tag a local port, in list order starting at
// BasePort. A tag keeps the port it has in prev, so a refresh does not move
// a server that is in use. free reports whether a port can be bound; ports
// that cannot (taken, or inside a range Windows reserved) are passed over.
func AssignPorts(tags []string, prev map[string]int, free func(port int) bool) (map[string]int, error) {
	return AssignPortsFrom(BasePort, tags, prev, free)
}

// AssignPortsFrom is AssignPorts with the first port chosen by the caller.
func AssignPortsFrom(base int, tags []string, prev map[string]int, free func(port int) bool) (map[string]int, error) {
	out := make(map[string]int, len(tags))
	taken := map[int]bool{}
	for _, t := range tags {
		if p, ok := prev[t]; ok && !taken[p] {
			out[t] = p
			taken[p] = true
		}
	}
	port := base
	for _, t := range tags {
		if _, ok := out[t]; ok {
			continue
		}
		for taken[port] || !free(port) {
			port++
			if port > 65000 {
				return nil, errors.New("no free local port for xray")
			}
		}
		out[t] = port
		taken[port] = true
		port++
	}
	return out, nil
}

// PortFree is the real test for AssignPorts: binding is the only honest
// answer on Windows.
func PortFree(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// Test runs "xray run -test" on a config and returns Xray's complaint if it
// does not accept it.
func Test(ctx context.Context, exe, configPath, dir string) error {
	out, err := runx.Output(ctx, 20*time.Second, exe, dir, "run", "-test", "-c", configPath)
	if err != nil {
		return fmt.Errorf("xray -test: %w: %s", err, lastLine(out))
	}
	return nil
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// NormalizeFlow keeps only VLESS flows accepted by Xray 26+ on raw TCP with
// TLS, REALITY, or VLESS Encryption, dropping legacy flows ("xtls-rprx-direct",
// "xtls-rprx-splice", "none", etc.) that fail config validation.
func NormalizeFlow(flow, network, security, encryption string) string {
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "", "tcp", "raw":
	default:
		return ""
	}
	sec := strings.ToLower(strings.TrimSpace(security))
	enc := strings.TrimSpace(encryption)
	hasEnc := enc != "" && !strings.EqualFold(enc, "none")
	if sec != "tls" && sec != "reality" && !hasEnc {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(flow)) {
	case "xtls-rprx-vision":
		return "xtls-rprx-vision"
	case "xtls-rprx-vision-udp443":
		return "xtls-rprx-vision-udp443"
	default:
		return ""
	}
}

// sanitizeXHTTPExtra validates that extra is a JSON object and cleans fields
// inside nested downloadSettings that Xray 26+ rejects (such as
// tlsSettings.allowInsecure, foreign sockopt mark/interface, padded REALITY
// public keys, or unknown uTLS fingerprints).
func sanitizeXHTTPExtra(extra string) (map[string]any, error) {
	if !strings.HasPrefix(extra, "{") || !json.Valid([]byte(extra)) {
		return nil, errors.New("битый параметр extra у XHTTP")
	}
	dec := json.NewDecoder(strings.NewReader(extra))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, errors.New("битый параметр extra у XHTTP")
	}
	sanitizeXHTTPExtraValue(m)
	return m, nil
}

func sanitizeXHTTPExtraValue(v any) {
	switch x := v.(type) {
	case map[string]any:
		if ts, ok := x["tlsSettings"].(map[string]any); ok {
			delete(ts, "allowInsecure")
			if fp, _ := ts["fingerprint"].(string); fp != "" {
				ts["fingerprint"] = NormalizeFingerprint(fp)
			}
		}
		if rs, ok := x["realitySettings"].(map[string]any); ok {
			if pbk, _ := rs["publicKey"].(string); strings.TrimSpace(pbk) != "" {
				rs["publicKey"] = normalizeKeyIf32(pbk)
			}
			if pw, _ := rs["password"].(string); strings.TrimSpace(pw) != "" {
				rs["password"] = normalizeKeyIf32(pw)
			}
			if fp, _ := rs["fingerprint"].(string); fp != "" {
				rs["fingerprint"] = NormalizeFingerprint(fp)
			}
		}
		if dl, ok := x["downloadSettings"].(map[string]any); ok {
			if rawPort, hasPort := dl["port"]; hasPort {
				if ps, ok := rawPort.(string); ok {
					if p, err := strconv.Atoi(strings.TrimSpace(ps)); err == nil && p > 0 {
						dl["port"] = p
					}
				}
			}
		}
		if so, ok := x["sockopt"].(map[string]any); ok {
			delete(so, "mark")
			delete(so, "interface")
			// Standalone URIs carry no auxiliary outbounds; only xray.Build's
			// built-in "direct" freedom outbound exists, so drop any other
			// dialerProxy tag that would pass -test and fail at dial time.
			if dp, hasDP := so["dialerProxy"]; hasDP {
				s, _ := dp.(string)
				if strings.TrimSpace(s) != "direct" {
					delete(so, "dialerProxy")
				} else {
					so["dialerProxy"] = "direct"
				}
			}
		}
		for _, child := range x {
			sanitizeXHTTPExtraValue(child)
		}
	case []any:
		for _, item := range x {
			sanitizeXHTTPExtraValue(item)
		}
	}
}

// NormalizeFingerprint returns a fingerprint Xray accepts, falling back to
// "chrome" when a panel sends an unknown value that would fail config load.
func NormalizeFingerprint(fp string) string {
	fp = strings.ToLower(strings.TrimSpace(fp))
	switch fp {
	case "":
		return ""
	case "chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq",
		"random", "randomized", "randomizednoalpn":
		return fp
	default:
		return "chrome"
	}
}

func splitCSV(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// normalizeKeyIf32 turns padded or standard-alphabet 32-byte base64 REALITY
// keys into raw URL-safe base64, which Xray requires.
func normalizeKeyIf32(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, enc := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding,
		base64.StdEncoding, base64.RawStdEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return base64.RawURLEncoding.EncodeToString(b)
		}
	}
	return s
}
