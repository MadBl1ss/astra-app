package subs

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"strelka/internal/xray"
	"strelka/proto"
)

var singBoxIgnoredTypes = map[string]bool{
	"selector": true,
	"urltest":  true,
	"direct":   true,
	"block":    true,
	"dns":      true,
	"tun":      true,
	"mixed":    true,
	"http":     true,
	"redirect": true,
	"tproxy":   true,
}

var singBoxSupportedTypes = map[string]bool{
	"vless":       true,
	"vmess":       true,
	"trojan":      true,
	"shadowsocks": true,
	"hysteria2":   true,
	"tuic":        true,
	"anytls":      true,
	"socks":       true,
	"wireguard":   true,
}

// singBoxForeignFields are panel-specific or deprecated sing-box fields that
// reference DNS/outbound tags absent from Astra's template or fail sing-box 1.14.
var singBoxForeignFields = []string{
	"detour",
	"domain_resolver",
	"domain_strategy",
	"bind_interface",
	"inet4_bind_address",
	"inet6_bind_address",
	"routing_mark",
}

func parseSingBoxJSON(text, prefix string, used map[string]int, useXray bool) ([]Server, []Skipped) {
	items := extractSingBoxItems(text)
	var good []parsedServer
	skipped := map[string]int{}

	for i, rawItem := range items {
		typ := strings.ToLower(strings.TrimSpace(stringField(rawItem, "type")))
		if typ == "" || singBoxIgnoredTypes[typ] {
			continue
		}
		if !singBoxSupportedTypes[typ] {
			skipped[fmt.Sprintf("протокол %s не поддерживается", typ)]++
			continue
		}
		ob := deepCloneMap(rawItem)
		for _, k := range singBoxForeignFields {
			delete(ob, k)
		}

		name := strings.TrimSpace(stringField(ob, "tag"))
		var host string
		var port int
		var err error

		if typ == "wireguard" {
			ob, host, port, err = normalizeSingBoxWireGuard(ob)
		} else {
			host, port, err = normalizeSingBoxOutbound(typ, ob)
		}
		if err != nil {
			skipped[err.Error()]++
			continue
		}
		if name == "" {
			name = fmt.Sprintf("%s:%d", host, port)
		}

		// When Xray is installed, upgrade sing-box REALITY VLESS/Trojan
		// (except legacy h2) and Xray-style gRPC custom paths (leading "/" or "|")
		// to Xray so panels enforcing minClientVer or Xray gRPC paths work.
		if useXray && (typ == "vless" || typ == "trojan") {
			if xob, ok := singBoxToXray(typ, ob, host, port); ok {
				if validateXrayOutbound(xob, host, port) == nil {
					good = append(good, parsedServer{
						name:     name,
						protocol: typ,
						host:     host,
						port:     port,
						via:      proto.ViaXray,
						xray:     xob,
						n:        i + 1,
					})
					continue
				}
			}
		}

		good = append(good, parsedServer{
			name:     name,
			protocol: typ,
			host:     host,
			port:     port,
			via:      proto.ViaSingBox,
			rawOut:   ob,
			n:        i + 1,
		})
	}

	return assembleServers(good, skipped, prefix, used)
}

func extractSingBoxItems(text string) []map[string]any {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[") {
		var arr []map[string]any
		if json.Unmarshal([]byte(text), &arr) != nil {
			return nil
		}
		var out []map[string]any
		for _, item := range arr {
			obs := mapSliceField(item, "outbounds")
			eps := mapSliceField(item, "endpoints")
			if len(obs) > 0 || len(eps) > 0 {
				remarks := strings.TrimSpace(stringField(item, "remarks"))
				nested := append(obs, eps...)
				for _, child := range nested {
					if remarks != "" && strings.TrimSpace(stringField(child, "tag")) == "" {
						cp := deepCloneMap(child)
						cp["tag"] = remarks
						out = append(out, cp)
					} else {
						out = append(out, child)
					}
				}
				continue
			}
			if stringField(item, "type") != "" {
				out = append(out, item)
			}
		}
		return out
	}
	var obj map[string]any
	if json.Unmarshal([]byte(text), &obj) != nil {
		return nil
	}
	var out []map[string]any
	out = append(out, mapSliceField(obj, "outbounds")...)
	out = append(out, mapSliceField(obj, "endpoints")...)
	if len(out) == 0 && stringField(obj, "type") != "" {
		out = append(out, obj)
	}
	return out
}

func normalizeSingBoxOutbound(typ string, ob map[string]any) (string, int, error) {
	ob["type"] = typ
	host := strings.TrimSpace(stringField(ob, "server"))
	port := intField(ob, "server_port")
	if typ == "hysteria2" {
		if sp := stringSliceField(ob, "server_ports"); len(sp) > 0 {
			if norm := parsePortRanges(strings.Join(sp, ",")); len(norm) > 0 {
				ob["server_ports"] = norm
				if port == 0 {
					port = firstPortFromRanges(norm)
				}
			}
		}
	}
	if err := validateHostPort(host, port); err != nil {
		return "", 0, err
	}
	if _, hasSP := ob["server_port"]; hasSP && port > 0 {
		ob["server_port"] = port
	}

	if err := normalizeSingBoxTLSMap(ob); err != nil {
		return "", 0, err
	}

	if tr, ok := ob["transport"].(map[string]any); ok {
		switch trType := strings.ToLower(strings.TrimSpace(stringField(tr, "type"))); trType {
		case "", "tcp", "raw":
			// sing-box has no "tcp"/"raw" transport type (raw TCP is the absence of transport).
			delete(ob, "transport")
		case "h2":
			tr["type"] = "http"
		default:
			tr["type"] = trType
		}
	}
	hasTransport := ob["transport"] != nil
	tlsMap, _ := ob["tls"].(map[string]any)
	hasTLS := tlsMap != nil && boolField(tlsMap, "enabled")

	switch typ {
	case "vless":
		id, err := normalizeUUID(stringField(ob, "uuid"))
		if err != nil {
			return "", 0, err
		}
		ob["uuid"] = id
		if f := normalizeSingBoxFlow(stringField(ob, "flow"), hasTransport, hasTLS); f != "" {
			ob["flow"] = f
		} else {
			delete(ob, "flow")
		}
	case "vmess":
		id, err := normalizeUUID(stringField(ob, "uuid"))
		if err != nil {
			return "", 0, err
		}
		ob["uuid"] = id
		ob["security"] = normalizeVMessSecurity(stringField(ob, "security"))
		if aid := intField(ob, "alter_id"); aid < 0 {
			delete(ob, "alter_id")
		}
	case "trojan":
		if strings.TrimSpace(stringField(ob, "password")) == "" {
			return "", 0, errors.New("в ссылке Trojan не указан пароль")
		}
	case "shadowsocks":
		m, pw, err := normalizeAndValidateSS(stringField(ob, "method"), stringField(ob, "password"))
		if err != nil {
			return "", 0, err
		}
		ob["method"] = m
		ob["password"] = pw
	case "hysteria2":
		if obfs, _ := ob["obfs"].(map[string]any); obfs != nil {
			ot := strings.TrimSpace(stringField(obfs, "type"))
			if ot == "" || strings.EqualFold(ot, "none") {
				delete(ob, "obfs")
			} else if !strings.EqualFold(ot, "salamander") {
				return "", 0, fmt.Errorf("неподдерживаемая обфускация Hysteria2 (%s)", ot)
			} else if strings.TrimSpace(stringField(obfs, "password")) == "" {
				return "", 0, errors.New("в настройках Hysteria2 не указан пароль обфускации")
			} else {
				obfs["type"] = "salamander"
			}
		}
		if hi := stringField(ob, "hop_interval"); hi != "" {
			if norm := parseDurationString(hi); norm != "" {
				ob["hop_interval"] = norm
			} else {
				delete(ob, "hop_interval")
			}
		}
	case "tuic":
		id, err := normalizeUUID(stringField(ob, "uuid"))
		if err != nil {
			return "", 0, err
		}
		ob["uuid"] = id
		if cc := normalizeTUICCongestion(stringField(ob, "congestion_control")); cc != "" {
			ob["congestion_control"] = cc
		} else {
			delete(ob, "congestion_control")
		}
		if rm := normalizeTUICRelayMode(stringField(ob, "udp_relay_mode")); rm != "" {
			ob["udp_relay_mode"] = rm
		} else {
			delete(ob, "udp_relay_mode")
		}
	case "anytls":
		if strings.TrimSpace(stringField(ob, "password")) == "" {
			return "", 0, errors.New("в ссылке AnyTLS не указан пароль")
		}
		if intField(ob, "min_idle_session") < 0 {
			delete(ob, "min_idle_session")
		}
	case "socks":
		if stringField(ob, "version") == "" {
			ob["version"] = "5"
		}
	}
	return host, port, nil
}

func normalizeSingBoxTLSMap(ob map[string]any) error {
	tlsMap, _ := ob["tls"].(map[string]any)
	if tlsMap == nil || !boolField(tlsMap, "enabled") {
		return nil
	}
	if utls, _ := tlsMap["utls"].(map[string]any); utls != nil {
		if fp := stringField(utls, "fingerprint"); fp != "" {
			utls["fingerprint"] = normalizeFingerprint(fp, false)
		}
	}
	if real, _ := tlsMap["reality"].(map[string]any); real != nil && boolField(real, "enabled") {
		pbk, err := validateRealityPublicKey(stringField(real, "public_key"))
		if err != nil {
			return err
		}
		sid, err := validateRealityShortID(stringField(real, "short_id"))
		if err != nil {
			return err
		}
		real["public_key"] = pbk
		real["short_id"] = sid
		utls, _ := tlsMap["utls"].(map[string]any)
		if utls == nil || stringField(utls, "fingerprint") == "" {
			tlsMap["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
		} else {
			utls["enabled"] = true
		}
	}
	return nil
}

// normalizeSingBoxWireGuard accepts both modern sing-box 1.11+ WireGuard
// endpoints ("address" + "peers") and legacy WireGuard outbounds
// ("local_address" + "server" + "peer_public_key"), converting legacy ones to
// the 1.14 endpoint schema.
func normalizeSingBoxWireGuard(ob map[string]any) (map[string]any, string, int, error) {
	privKey, err := validateWGKey(stringField(ob, "private_key"))
	if err != nil {
		return nil, "", 0, err
	}

	// Legacy outbound format: local_address + server + server_port + peer_public_key.
	peers := mapSliceField(ob, "peers")
	if len(peers) == 0 && stringField(ob, "server") != "" {
		host := strings.TrimSpace(stringField(ob, "server"))
		port := intField(ob, "server_port")
		if err := validateHostPort(host, port); err != nil {
			return nil, "", 0, err
		}
		pubKey, err := validateWGKey(stringField(ob, "peer_public_key"))
		if err != nil {
			return nil, "", 0, err
		}
		var psk string
		if raw := stringField(ob, "pre_shared_key"); raw != "" {
			if psk, err = validateWGKey(raw); err != nil {
				return nil, "", 0, err
			}
		}
		addrList := stringSliceField(ob, "local_address")
		if len(addrList) == 0 {
			addrList = stringSliceField(ob, "address")
		}
		addrs, err := parseWGCIDRs(strings.Join(addrList, ","))
		if err != nil {
			return nil, "", 0, err
		}
		res, err := parseWGReservedAny(ob["reserved"])
		if err != nil {
			return nil, "", 0, err
		}
		mtu := intField(ob, "mtu")
		return buildWGEndpoint(host, port, privKey, pubKey, psk, addrs, res, mtu), host, port, nil
	}

	if len(peers) == 0 {
		return nil, "", 0, errors.New("в конфиге WireGuard нет пира")
	}
	addrList := stringSliceField(ob, "address")
	addrs, err := parseWGCIDRs(strings.Join(addrList, ","))
	if err != nil {
		return nil, "", 0, err
	}

	firstHost := ""
	firstPort := 0
	normPeers := make([]any, 0, len(peers))
	for i, peer := range peers {
		h := strings.TrimSpace(stringField(peer, "address"))
		if h == "" {
			h = strings.TrimSpace(stringField(peer, "server"))
		}
		p := intField(peer, "port")
		if p == 0 {
			p = intField(peer, "server_port")
		}
		if err := validateHostPort(h, p); err != nil {
			return nil, "", 0, err
		}
		if i == 0 {
			firstHost, firstPort = h, p
		}
		pubKey, err := validateWGKey(stringField(peer, "public_key"))
		if err != nil {
			return nil, "", 0, err
		}
		np := map[string]any{
			"address":    h,
			"port":       p,
			"public_key": pubKey,
		}
		if raw := stringField(peer, "pre_shared_key"); raw != "" {
			psk, err := validateWGKey(raw)
			if err != nil {
				return nil, "", 0, err
			}
			np["pre_shared_key"] = psk
		}
		allowed := stringSliceField(peer, "allowed_ips")
		if len(allowed) == 0 {
			allowed = []string{"0.0.0.0/0", "::/0"}
		}
		np["allowed_ips"] = allowed
		if res, err := parseWGReservedAny(peer["reserved"]); err != nil {
			return nil, "", 0, err
		} else if len(res) == 3 {
			np["reserved"] = res
		}
		normPeers = append(normPeers, np)
	}

	ep := map[string]any{
		"type":        "wireguard",
		"address":     addrs,
		"private_key": privKey,
		"peers":       normPeers,
	}
	if mtu := intField(ob, "mtu"); mtu >= 576 && mtu <= 9000 {
		ep["mtu"] = mtu
	}
	return ep, firstHost, firstPort, nil
}

func parseWGReservedAny(v any) ([]int, error) {
	if v == nil {
		return nil, nil
	}
	switch x := v.(type) {
	case string:
		return parseWGReserved(x)
	case []int:
		if len(x) == 0 {
			return nil, nil
		}
		if len(x) != 3 {
			return nil, errors.New("некорректное поле reserved для WireGuard")
		}
		for _, n := range x {
			if n < 0 || n > 255 {
				return nil, errors.New("некорректное поле reserved для WireGuard")
			}
		}
		return x, nil
	case []any:
		if len(x) == 0 {
			return nil, nil
		}
		if len(x) != 3 {
			return nil, errors.New("некорректное поле reserved для WireGuard")
		}
		out := make([]int, 3)
		for i, item := range x {
			n, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(item)))
			if err != nil || n < 0 || n > 255 {
				return nil, errors.New("некорректное поле reserved для WireGuard")
			}
			out[i] = n
		}
		return out, nil
	default:
		return nil, nil
	}
}

func firstPortFromRanges(ranges []string) int {
	for _, r := range ranges {
		a, _, _ := strings.Cut(strings.ReplaceAll(strings.TrimSpace(r), "-", ":"), ":")
		if p, err := strconv.Atoi(strings.TrimSpace(a)); err == nil && p > 0 {
			return p
		}
	}
	return 0
}

// singBoxToXray converts a sing-box VLESS/Trojan outbound to an Xray outbound
// when Xray handles it better or exclusively: REALITY (so panels with
// minClientVer accept it, except legacy h2) or gRPC with an Xray custom path
// (service_name starting with "/" or containing "|", which sing-box escapes).
func singBoxToXray(typ string, ob map[string]any, host string, port int) (map[string]any, bool) {
	tlsMap, _ := ob["tls"].(map[string]any)
	hasTLS := tlsMap != nil && boolField(tlsMap, "enabled")
	real, _ := tlsMap["reality"].(map[string]any)
	isReality := hasTLS && real != nil && boolField(real, "enabled")

	tr, _ := ob["transport"].(map[string]any)
	isXrayGRPC := tr != nil &&
		strings.EqualFold(strings.TrimSpace(stringField(tr, "type")), "grpc") &&
		xray.NeedsGRPC(stringField(tr, "service_name"), "", "", "")

	if !isReality && !isXrayGRPC {
		return nil, false
	}

	q := url.Values{}
	switch {
	case isReality:
		q.Set("security", "reality")
		q.Set("pbk", stringField(real, "public_key"))
		if sid := stringField(real, "short_id"); sid != "" {
			q.Set("sid", sid)
		}
	case hasTLS:
		q.Set("security", "tls")
		if alpn := stringSliceField(tlsMap, "alpn"); len(alpn) > 0 {
			q.Set("alpn", strings.Join(alpn, ","))
		}
	case typ == "vless":
		// Xray 26+ rejects VLESS without TLS, REALITY, or VLESS encryption.
		return nil, false
	default:
		q.Set("security", "none")
	}
	if hasTLS {
		if sni := stringField(tlsMap, "server_name"); sni != "" {
			q.Set("sni", sni)
		}
		if utls, _ := tlsMap["utls"].(map[string]any); utls != nil {
			if fp := stringField(utls, "fingerprint"); fp != "" {
				q.Set("fp", fp)
			}
		}
	}
	if tr != nil {
		tType := strings.ToLower(strings.TrimSpace(stringField(tr, "type")))
		switch tType {
		case "ws":
			q.Set("type", "ws")
			p := stringField(tr, "path")
			if ed := intField(tr, "max_early_data"); ed > 0 && !strings.Contains(p, "ed=") {
				sep := "?"
				if strings.Contains(p, "?") {
					sep = "&"
				}
				p = fmt.Sprintf("%s%sed=%d", orDefault(p, "/"), sep, ed)
			}
			if p != "" {
				q.Set("path", p)
			}
			if hdrs, _ := tr["headers"].(map[string]any); hdrs != nil {
				if h := mapGetCI(hdrs, "Host"); h != "" {
					q.Set("host", h)
				}
			}
		case "grpc":
			q.Set("type", "grpc")
			if sn := stringField(tr, "service_name"); sn != "" {
				q.Set("serviceName", sn)
			}
		case "httpupgrade":
			q.Set("type", "httpupgrade")
			if p := stringField(tr, "path"); p != "" {
				q.Set("path", p)
			}
			if h := stringField(tr, "host"); h != "" {
				q.Set("host", h)
			}
		default:
			// Legacy http/h2 or custom transports stay on sing-box.
			return nil, false
		}
	}

	var u url.URL
	u.Scheme = typ
	u.Host = fmt.Sprintf("%s:%d", host, port)
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		u.Host = fmt.Sprintf("[%s]:%d", host, port)
	}
	if typ == "vless" {
		u.User = url.User(stringField(ob, "uuid"))
		if f := stringField(ob, "flow"); f != "" {
			q.Set("flow", f)
		}
	} else {
		u.User = url.User(stringField(ob, "password"))
	}
	u.RawQuery = q.Encode()
	xob, _, err := xray.Outbound(u.String())
	if err != nil {
		return nil, false
	}
	return xob, true
}
