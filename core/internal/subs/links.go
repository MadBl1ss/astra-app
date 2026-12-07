// Package subs downloads subscriptions and turns share links into servers.
// Everything here is a pure function of its input: no files, no state. Who
// owns the servers and where they are kept is the profile's business.
package subs

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"strelka/internal/xray"
	"strelka/proto"
)

// Server is one server of a subscription, ready for both config builders.
type Server struct {
	// ID is the stable tag: the outbound's tag in sing-box and in Xray, and
	// the server's id on the wire.
	ID       string `json:"id"`
	Name     string `json:"name"`
	Country  string `json:"country,omitempty"` // ISO code, "" when the name shows none
	Protocol string `json:"protocol"`          // vless | trojan | shadowsocks | hysteria2
	Via      string `json:"via"`               // sing-box | xray
	Host     string `json:"host"`
	Port     int    `json:"port"`

	// Outbound is the sing-box outbound, tag included. A server that goes
	// through Xray has none: sing-box reaches it over a local SOCKS port that
	// is only known when the config is built.
	Outbound json.RawMessage `json:"outbound,omitempty"`
	// Xray is the Xray outbound, tag included; nil when sing-box talks to the
	// server itself.
	Xray json.RawMessage `json:"xray,omitempty"`
}

// Skipped counts the links of one subscription that could not be used for
// one reason. The reason is a Russian text fit for the journal.
type Skipped struct {
	Reason string
	Count  int
}

// outbound covers every protocol the parser understands. Fields a protocol
// does not use stay empty and are dropped by omitempty.
type outbound struct {
	Type           string     `json:"type"`
	Tag            string     `json:"tag"`
	Server         string     `json:"server"`
	ServerPort     int        `json:"server_port,omitempty"`
	ServerPorts    []string   `json:"server_ports,omitempty"`
	HopInterval    string     `json:"hop_interval,omitempty"`
	UpMbps         int        `json:"up_mbps,omitempty"`
	DownMbps       int        `json:"down_mbps,omitempty"`
	UUID           string     `json:"uuid,omitempty"`
	Flow           string     `json:"flow,omitempty"`
	Method         string     `json:"method,omitempty"`
	Password       string     `json:"password,omitempty"`
	Plugin         string     `json:"plugin,omitempty"`
	PluginOpts     string     `json:"plugin_opts,omitempty"`
	Obfs           *obfsOpts  `json:"obfs,omitempty"`
	TLS            *tlsOpts   `json:"tls,omitempty"`
	Transport      *transport `json:"transport,omitempty"`
	PacketEncoding string     `json:"packet_encoding,omitempty"`

	// rangeOnly marks Hysteria2 links whose host carried only a port range
	// (hy2://pw@host:20000-30000): ServerPort still holds the first port for
	// validation and display, while the marshaled sing-box outbound uses
	// server_ports alone.
	rangeOnly bool
}

type tlsOpts struct {
	Enabled    bool         `json:"enabled"`
	ServerName string       `json:"server_name,omitempty"`
	Insecure   bool         `json:"insecure,omitempty"`
	ALPN       []string     `json:"alpn,omitempty"`
	UTLS       *utlsOpts    `json:"utls,omitempty"`
	Reality    *realityOpts `json:"reality,omitempty"`
}

type utlsOpts struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type realityOpts struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key,omitempty"`
	ShortID   string `json:"short_id,omitempty"`
}

type obfsOpts struct {
	Type     string `json:"type"`
	Password string `json:"password,omitempty"`
}

type transport struct {
	Type                string            `json:"type"`
	Path                string            `json:"path,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	Host                string            `json:"host,omitempty"`
	ServiceName         string            `json:"service_name,omitempty"`
	MaxEarlyData        int               `json:"max_early_data,omitempty"`
	EarlyDataHeaderName string            `json:"early_data_header_name,omitempty"`
}

var tagMarker = regexp.MustCompile(`\[([^\]]+)\]`)

// ReservedTags are the tags the config template uses itself; no server may
// take them.
func ReservedTags() map[string]int {
	return map[string]int{"proxy": 1, "direct": 1}
}

// ParseLinks turns share links into servers tagged "<prefix>-<label>". used
// holds the tags already taken and is extended with the new ones. With
// useXray, links that need Xray (see xray.Needs) become Xray servers; without
// it REALITY falls back to sing-box and XHTTP is skipped.
func ParseLinks(links []string, prefix string, used map[string]int, useXray bool) ([]Server, []Skipped) {
	type parsed struct {
		ob   *outbound
		xray map[string]any
		name string
		n    int // 1-based position in the subscription
	}
	var good []parsed
	skipped := map[string]int{}

	for i, link := range links {
		link = cleanLinkInput(link)
		scheme, _, _ := strings.Cut(link, "://")
		scheme = strings.ToLower(scheme)
		var ob *outbound
		var xob map[string]any
		var name string
		var err error
		switch scheme {
		case "vless", "trojan":
			if u, host, port, e := xray.SplitLink(link); e == nil && useXray && xray.Needs(u.Query()) {
				xob, name, err = xray.Outbound(link)
				// sing-box gets a socks outbound later; this one only carries
				// the address through the checks below.
				typ := "vless"
				if scheme == "trojan" {
					typ = "trojan"
				}
				ob = &outbound{Type: typ, Server: host, ServerPort: port}
			} else if scheme == "vless" {
				ob, name, err = parseVLESS(link)
			} else {
				ob, name, err = parseTrojan(link)
			}
		case "ss":
			ob, name, err = parseSS(link)
		case "hysteria2", "hy2":
			ob, name, err = parseHysteria2(link)
		default:
			err = fmt.Errorf("протокол %s не поддерживается", scheme)
		}
		if err == nil && (ob.Server == "" || ob.Server == "0.0.0.0" || ob.ServerPort < 2) {
			// Panels put these in as notices ("App not supported", "limit
			// reached"), not as servers.
			err = errors.New("заглушка вместо сервера")
		}
		if err != nil {
			skipped[err.Error()]++
			continue
		}
		good = append(good, parsed{ob, xob, name, i + 1})
	}

	// Some panels shuffle the list on every request. Sorting by name keeps
	// "lider-DE2" the same server from one refresh to the next.
	sort.SliceStable(good, func(a, b int) bool { return good[a].name < good[b].name })

	var out []Server
	for _, p := range good {
		label, country := NameLabel(p.name)
		if label == "" {
			label = fmt.Sprintf("srv%d", p.n)
		}
		tag := UniqueTag(joinTag(prefix, label), used)
		s := Server{
			ID:       tag,
			Name:     strings.TrimSpace(p.name),
			Country:  country,
			Protocol: p.ob.Type,
			Via:      proto.ViaSingBox,
			Host:     p.ob.Server,
			Port:     p.ob.ServerPort,
		}
		if s.Name == "" {
			s.Name = tag
		}
		if p.xray != nil {
			p.xray["tag"] = tag
			s.Via = proto.ViaXray
			s.Xray, _ = json.Marshal(p.xray)
		} else {
			ob := *p.ob
			ob.Tag = tag
			if ob.rangeOnly && len(ob.ServerPorts) > 0 {
				ob.ServerPort = 0
			}
			s.Outbound, _ = json.Marshal(&ob)
		}
		out = append(out, s)
	}

	var skips []Skipped
	for r, n := range skipped {
		skips = append(skips, Skipped{Reason: r, Count: n})
	}
	sort.Slice(skips, func(a, b int) bool { return skips[a].Reason < skips[b].Reason })
	return out, skips
}

func parseVLESS(link string) (*outbound, string, error) {
	u, host, port, err := xray.SplitLink(link)
	if err != nil {
		return nil, "", err
	}
	q := u.Query()
	if e := q.Get("encryption"); e != "" && e != "none" {
		return nil, "", errors.New("VLESS encryption не поддерживается sing-box")
	}
	ob := &outbound{
		Type:           "vless",
		Server:         host,
		ServerPort:     port,
		UUID:           u.User.Username(),
		PacketEncoding: "xudp",
	}
	ob.TLS = tlsFromQuery(q, q.Get("security"))
	if ob.Transport, err = transportFromQuery(q); err != nil {
		return nil, "", err
	}
	// XTLS flow is valid only over raw TCP with TLS/REALITY; drop "none" and
	// stray flow parameters on WS/gRPC/HTTP transports.
	if f := strings.TrimSpace(q.Get("flow")); f != "" && !strings.EqualFold(f, "none") && ob.Transport == nil && ob.TLS != nil {
		ob.Flow = f
	}
	return ob, u.Fragment, nil
}

func parseTrojan(link string) (*outbound, string, error) {
	u, host, port, err := xray.SplitLink(link)
	if err != nil {
		return nil, "", err
	}
	q := u.Query()
	ob := &outbound{
		Type:       "trojan",
		Server:     host,
		ServerPort: port,
		Password:   u.User.Username(),
	}
	// Trojan runs over TLS unless the link explicitly says otherwise.
	ob.TLS = tlsFromQuery(q, orDefault(q.Get("security"), "tls"))
	if ob.Transport, err = transportFromQuery(q); err != nil {
		return nil, "", err
	}
	return ob, u.Fragment, nil
}

func parseHysteria2(link string) (*outbound, string, error) {
	rewritten, hostRanges, rangeOnly := extractHy2HostPorts(link)
	u, host, port, err := xray.SplitLink(rewritten)
	if err != nil {
		return nil, "", err
	}
	q := u.Query()
	pass := u.User.Username()
	if p, ok := u.User.Password(); ok {
		pass += ":" + p
	}
	ob := &outbound{
		Type:       "hysteria2",
		Server:     host,
		ServerPort: port,
		Password:   pass,
		TLS:        tlsFromQuery(q, "tls"),
		rangeOnly:  rangeOnly,
	}
	var ports []string
	ports = append(ports, hostRanges...)
	if mp := q.Get("mport"); mp != "" {
		ports = append(ports, parsePortRanges(mp)...)
	}
	if len(ports) > 0 {
		ob.ServerPorts = ports
		if hop := parseHopInterval(orDefault(q.Get("mportHopInt"), orDefault(q.Get("hop_interval"), q.Get("hop-interval")))); hop != "" {
			ob.HopInterval = hop
		}
	}
	if up := parseMbps(q.Get("upmbps")); up > 0 {
		ob.UpMbps = up
	}
	if down := parseMbps(q.Get("downmbps")); down > 0 {
		ob.DownMbps = down
	}
	// Panels frequently emit obfs=none; sing-box only accepts real obfs types
	// like "salamander" and rejects "none" during config validation.
	if o := strings.TrimSpace(q.Get("obfs")); o != "" && !strings.EqualFold(o, "none") {
		ob.Obfs = &obfsOpts{Type: o, Password: q.Get("obfs-password")}
	}
	return ob, u.Fragment, nil
}

// extractHy2HostPorts turns "hy2://pw@host:20000-30000/?sni=…" into a
// standard single-port URL for url.Parse and returns the sing-box port ranges.
func extractHy2HostPorts(link string) (rewritten string, ranges []string, rangeOnly bool) {
	clean := cleanLinkInput(link)
	scheme, rest, ok := strings.Cut(clean, "://")
	if !ok {
		return clean, nil, false
	}
	beforeFrag, frag, hasFrag := strings.Cut(rest, "#")
	beforeQuery, query, hasQuery := strings.Cut(beforeFrag, "?")
	authority, path, hasPath := strings.Cut(beforeQuery, "/")
	userinfo, hostport, hasAt := cutLast(authority, "@")
	if !hasAt {
		return clean, nil, false
	}
	// Find the port separator outside an IPv6 bracketed literal.
	colon := strings.LastIndex(hostport, ":")
	if colon < 0 || strings.Contains(hostport[colon:], "]") {
		return clean, nil, false
	}
	portSpec := hostport[colon+1:]
	if !strings.ContainsAny(portSpec, "-,") {
		return clean, nil, false
	}
	ranges = parsePortRanges(portSpec)
	if len(ranges) == 0 {
		return clean, nil, false
	}
	firstPort, _, _ := strings.Cut(ranges[0], ":")
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	b.WriteString(userinfo)
	b.WriteByte('@')
	b.WriteString(hostport[:colon+1])
	b.WriteString(firstPort)
	if hasPath {
		b.WriteByte('/')
		b.WriteString(path)
	}
	if hasQuery {
		b.WriteByte('?')
		b.WriteString(query)
	}
	if hasFrag {
		b.WriteByte('#')
		b.WriteString(frag)
	}
	return b.String(), ranges, true
}

// parsePortRanges turns Hysteria2 mport specs ("20000-30000,443") into
// sing-box server_ports entries ("20000:30000", "443:443").
func parsePortRanges(spec string) []string {
	var out []string
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		part = strings.ReplaceAll(part, ":", "-")
		if a, b, ok := strings.Cut(part, "-"); ok {
			p1, err1 := strconv.Atoi(strings.TrimSpace(a))
			p2, err2 := strconv.Atoi(strings.TrimSpace(b))
			if err1 == nil && err2 == nil && p1 > 0 && p2 >= p1 && p2 <= 65535 {
				out = append(out, fmt.Sprintf("%d:%d", p1, p2))
			}
		} else if p, err := strconv.Atoi(part); err == nil && p > 0 && p <= 65535 {
			out = append(out, fmt.Sprintf("%d:%d", p, p))
		}
	}
	return out
}

func parseHopInterval(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return fmt.Sprintf("%ds", n)
	}
	return v
}

func parseMbps(v string) int {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.TrimSpace(strings.TrimSuffix(v, "mbps"))
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// parseSS reads both Shadowsocks link styles:
//
//	ss://BASE64(method:password)@host:port?plugin=...#name   (SIP002)
//	ss://BASE64(method:password@host:port)#name              (legacy)
//
// Not through url.Parse: base64 may carry '/' and '+', which it would take
// for a path.
func parseSS(link string) (*outbound, string, error) {
	link = cleanLinkInput(link)
	_, body, _ := strings.Cut(link, "://")
	body, frag, _ := strings.Cut(body, "#")
	name, err := url.PathUnescape(frag)
	if err != nil {
		name = frag
	}
	body, query, _ := strings.Cut(body, "?")
	body = strings.TrimSuffix(body, "/")

	broken := errors.New("битая ссылка")
	userinfo, hostport, ok := cutLast(body, "@")
	if !ok {
		dec, err := decodeB64(body)
		if err != nil {
			return nil, "", broken
		}
		if userinfo, hostport, ok = cutLast(dec, "@"); !ok {
			return nil, "", broken
		}
	} else if un, err := url.PathUnescape(userinfo); err == nil && strings.Contains(un, ":") {
		userinfo = un // SIP022 keys go in plain, percent-encoded
	} else if dec, err := decodeB64(userinfo); err == nil {
		userinfo = dec
	} else {
		return nil, "", broken
	}

	method, pass, ok := strings.Cut(userinfo, ":")
	if !ok {
		return nil, "", broken
	}
	u, err := url.Parse("ss://" + hostport)
	if err != nil {
		return nil, "", broken
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return nil, "", errors.New("ссылка без порта")
	}

	ob := &outbound{
		Type:       "shadowsocks",
		Server:     u.Hostname(),
		ServerPort: port,
		Method:     method,
		Password:   pass,
	}
	if q, err := url.ParseQuery(query); err == nil {
		if p := q.Get("plugin"); p != "" {
			plugin, opts, _ := strings.Cut(p, ";")
			if plugin == "simple-obfs" {
				plugin = "obfs-local"
			}
			if plugin != "obfs-local" && plugin != "v2ray-plugin" {
				return nil, "", fmt.Errorf("плагин %s не поддерживается sing-box", plugin)
			}
			ob.Plugin, ob.PluginOpts = plugin, opts
		}
	}
	return ob, name, nil
}

func tlsFromQuery(q url.Values, sec string) *tlsOpts {
	sec = strings.ToLower(sec)
	if sec != "tls" && sec != "reality" {
		return nil
	}
	t := &tlsOpts{Enabled: true, ServerName: q.Get("sni")}
	if isTruthy(q.Get("allowInsecure")) || isTruthy(q.Get("insecure")) {
		t.Insecure = true
	}
	if a := q.Get("alpn"); a != "" {
		t.ALPN = strings.Split(a, ",")
	}
	fp := q.Get("fp")
	if sec == "reality" {
		// sing-box builds the Reality handshake with uTLS only.
		fp = orDefault(fp, "chrome")
		t.Reality = &realityOpts{Enabled: true, PublicKey: q.Get("pbk"), ShortID: q.Get("sid")}
	}
	if fp != "" {
		t.UTLS = &utlsOpts{Enabled: true, Fingerprint: fp}
	}
	return t
}

func transportFromQuery(q url.Values) (*transport, error) {
	switch typ := strings.ToLower(q.Get("type")); typ {
	case "", "tcp", "raw":
		if q.Get("headerType") == "http" {
			return nil, errors.New("TCP с HTTP-маскировкой не поддерживается sing-box")
		}
		return nil, nil
	case "ws":
		path, ed := splitWSEarlyData(orDefault(q.Get("path"), "/"))
		tr := &transport{Type: "ws", Path: path}
		if ed > 0 {
			tr.MaxEarlyData = ed
			tr.EarlyDataHeaderName = "Sec-WebSocket-Protocol"
		}
		if h := q.Get("host"); h != "" {
			tr.Headers = map[string]string{"Host": h}
		}
		return tr, nil
	case "grpc":
		return &transport{Type: "grpc", ServiceName: q.Get("serviceName")}, nil
	case "httpupgrade":
		return &transport{Type: "httpupgrade", Path: orDefault(q.Get("path"), "/"), Host: q.Get("host")}, nil
	case "http", "h2":
		return &transport{Type: "http", Path: q.Get("path"), Host: q.Get("host")}, nil
	default:
		return nil, fmt.Errorf("транспорт %s не поддерживается sing-box", typ)
	}
}

// splitWSEarlyData extracts "?ed=2048" from a WebSocket path into sing-box's
// max_early_data setting, keeping any other query parameters intact.
func splitWSEarlyData(rawPath string) (string, int) {
	p, rawQ, ok := strings.Cut(rawPath, "?")
	if !ok {
		return rawPath, 0
	}
	q, err := url.ParseQuery(rawQ)
	if err != nil || !q.Has("ed") {
		return rawPath, 0
	}
	ed, err := strconv.Atoi(strings.TrimSpace(q.Get("ed")))
	if err != nil || ed <= 0 {
		return rawPath, 0
	}
	q.Del("ed")
	if enc := q.Encode(); enc != "" {
		return p + "?" + enc, ed
	}
	return orDefault(p, "/"), ed
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// NameLabel turns a server's display name into a short tag and, when the
// name shows one, its exit country. Providers mark the server as "[FI]" or
// with a flag emoji, often both ("🇷🇺 [RU3] ..."); failing either, the first
// word of the name will do. The flag is the more reliable country: markers
// carry counters and nicknames like RU3 or SW.
func NameLabel(name string) (label, country string) {
	country = flagCountry(name)
	if m := tagMarker.FindStringSubmatch(name); m != nil {
		label = m[1]
	} else if country != "" {
		label = country
	} else {
		for _, w := range strings.FieldsFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
			if !isDigits(w) {
				label = w
				break
			}
		}
	}
	if r := []rune(label); len(r) > 20 {
		label = string(r[:20])
	}
	if country == "" && len(label) == 2 && strings.ToUpper(label) == label {
		country = label
	}
	return label, country
}

// flagCountry reads the first flag emoji: two regional indicator symbols,
// one per letter of the ISO country code.
func flagCountry(s string) string {
	r := []rune(s)
	for i := 0; i+1 < len(r); i++ {
		if isRegional(r[i]) && isRegional(r[i+1]) {
			return string([]rune{'A' + r[i] - 0x1F1E6, 'A' + r[i+1] - 0x1F1E6})
		}
	}
	return ""
}

func isRegional(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

func isDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func joinTag(prefix, label string) string {
	if prefix == "" {
		return label
	}
	return prefix + "-" + label
}

// UniqueTag returns tag, or tag with the first free number appended, and
// records the result in used.
func UniqueTag(tag string, used map[string]int) string {
	n, seen := used[tag]
	if !seen {
		used[tag] = 1
		return tag
	}
	for {
		n++
		t := fmt.Sprintf("%s%d", tag, n)
		if _, taken := used[t]; !taken {
			used[tag] = n
			used[t] = 1
			return t
		}
	}
}

func decodeB64(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b), nil
		}
	}
	return "", errors.New("не base64")
}

func cutLast(s, sep string) (before, after string, ok bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
