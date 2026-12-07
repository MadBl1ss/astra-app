package subs

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"

	"strelka/internal/xray"
	"strelka/proto"
)

type clashDoc struct {
	Proxies []map[string]any `yaml:"proxies"`
}

// parseClashYAML parses a Clash / Mihomo YAML subscription ("proxies:" list)
// into Astra servers.
func parseClashYAML(text, prefix string, used map[string]int, useXray bool) ([]Server, []Skipped) {
	var doc clashDoc
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, []Skipped{{Reason: "битый Clash YAML", Count: 1}}
	}
	var good []parsedServer
	skipped := map[string]int{}

	for i, raw := range doc.Proxies {
		ps, err := convertClashProxy(raw, useXray)
		if err != nil {
			skipped[err.Error()]++
			continue
		}
		ps.n = i + 1
		good = append(good, ps)
	}

	return assembleServers(good, skipped, prefix, used)
}

func convertClashProxy(p map[string]any, useXray bool) (parsedServer, error) {
	typ := strings.ToLower(strings.TrimSpace(stringField(p, "type")))
	name := strings.TrimSpace(stringField(p, "name"))
	host := strings.TrimSpace(stringField(p, "server"))
	port := intField(p, "port")

	switch typ {
	case "vless":
		return clashVLESSOrTrojan("vless", p, name, host, port, useXray)
	case "trojan":
		return clashVLESSOrTrojan("trojan", p, name, host, port, useXray)
	case "vmess":
		return clashVMess(p, name, host, port, useXray)
	case "ss", "shadowsocks":
		return clashSS(p, name, host, port)
	case "hysteria2", "hy2":
		return clashHysteria2(p, name, host, port)
	case "tuic":
		return clashTUIC(p, name, host, port)
	case "anytls":
		return clashAnyTLS(p, name, host, port)
	case "wireguard", "wg":
		return clashWireGuard(p, name, host, port)
	case "socks5", "socks":
		return clashSocks(p, name, host, port)
	default:
		if typ == "" {
			return parsedServer{}, errors.New("битая запись в Clash YAML")
		}
		return parsedServer{}, fmt.Errorf("протокол %s не поддерживается", typ)
	}
}

func clashVLESSOrTrojan(scheme string, p map[string]any, name, host string, port int, useXray bool) (parsedServer, error) {
	q := url.Values{}
	netType := strings.ToLower(strings.TrimSpace(stringField(p, "network")))
	switch netType {
	case "", "tcp", "raw":
		if httpOpts := subMap(p, "http-opts"); httpOpts != nil {
			q.Set("type", "tcp")
			q.Set("headerType", "http")
			if paths := stringSliceField(httpOpts, "path"); len(paths) > 0 {
				q.Set("path", paths[0])
			}
			if hdrs := subMap(httpOpts, "headers"); hdrs != nil {
				if hs := mapSliceGetCI(hdrs, "Host"); len(hs) > 0 {
					q.Set("host", strings.Join(hs, ","))
				}
			}
		}
	case "http":
		// In Clash YAML, network: http with http-opts means TCP HTTP header
		// masquerading, whereas h2 uses network: h2 + h2-opts.
		if httpOpts := subMap(p, "http-opts"); httpOpts != nil {
			q.Set("type", "tcp")
			q.Set("headerType", "http")
			if paths := stringSliceField(httpOpts, "path"); len(paths) > 0 {
				q.Set("path", paths[0])
			}
			if hdrs := subMap(httpOpts, "headers"); hdrs != nil {
				if hs := mapSliceGetCI(hdrs, "Host"); len(hs) > 0 {
					q.Set("host", strings.Join(hs, ","))
				}
			}
		} else {
			q.Set("type", "http")
		}
	case "ws":
		ws := subMap(p, "ws-opts")
		if boolField(ws, "v2ray-http-upgrade") {
			q.Set("type", "httpupgrade")
		} else {
			q.Set("type", "ws")
		}
		if ws != nil {
			path := stringField(ws, "path")
			if q.Get("type") == "ws" {
				if ed := intField(ws, "max-early-data"); ed > 0 && !strings.Contains(path, "ed=") {
					sep := "?"
					if strings.Contains(path, "?") {
						sep = "&"
					}
					path = fmt.Sprintf("%s%sed=%d", orDefault(path, "/"), sep, ed)
				}
			}
			if path != "" {
				q.Set("path", path)
			}
			if hdrs := subMap(ws, "headers"); hdrs != nil {
				if h := mapGetCI(hdrs, "Host"); h != "" {
					q.Set("host", h)
				}
			}
		}
	case "grpc":
		q.Set("type", "grpc")
		if gs := subMap(p, "grpc-opts"); gs != nil {
			if sn := orDefault(stringField(gs, "grpc-service-name"), stringField(gs, "service-name")); sn != "" {
				q.Set("serviceName", sn)
			}
			if mode := orDefault(stringField(gs, "grpc-mode"), stringField(gs, "mode")); mode != "" {
				q.Set("mode", mode)
			}
			if auth := orDefault(stringField(gs, "authority"), stringField(gs, "grpc-authority")); auth != "" {
				q.Set("authority", auth)
			}
		}
	case "h2":
		q.Set("type", "h2")
		if h2 := subMap(p, "h2-opts"); h2 != nil {
			if path := stringField(h2, "path"); path != "" {
				q.Set("path", path)
			}
			if hs := stringSliceField(h2, "host"); len(hs) > 0 {
				q.Set("host", strings.Join(hs, ","))
			}
		}
	case "httpupgrade":
		q.Set("type", "httpupgrade")
		if ws := subMap(p, "ws-opts"); ws != nil {
			if path := stringField(ws, "path"); path != "" {
				q.Set("path", path)
			}
			if hdrs := subMap(ws, "headers"); hdrs != nil {
				if h := mapGetCI(hdrs, "Host"); h != "" {
					q.Set("host", h)
				}
			}
		}
	case "xhttp", "splithttp":
		q.Set("type", "xhttp")
		if xs := subMap(p, "xhttp-opts"); xs != nil {
			if path := stringField(xs, "path"); path != "" {
				q.Set("path", path)
			}
			if h := stringField(xs, "host"); h != "" {
				q.Set("host", h)
			}
			if m := stringField(xs, "mode"); m != "" {
				q.Set("mode", m)
			}
			if ex, ok := xs["extra"]; ok && ex != nil {
				if raw, ok := yamlExtraToJSON(ex); ok {
					q.Set("extra", raw)
				}
			}
		}
	case "kcp":
		q.Set("type", "kcp")
		if ks := subMap(p, "kcp-opts"); ks != nil {
			if seed := stringField(ks, "seed"); seed != "" {
				q.Set("seed", seed)
			}
			ht := orDefault(stringField(ks, "header-type"), stringField(ks, "type"))
			if ht == "" {
				if hdr := subMap(ks, "header"); hdr != nil {
					ht = stringField(hdr, "type")
				}
			}
			if ht != "" {
				q.Set("headerType", ht)
			}
		}
	default:
		q.Set("type", netType)
	}

	sni := orDefault(stringField(p, "servername"), stringField(p, "sni"))
	if sni != "" {
		q.Set("sni", sni)
	}
	// In Clash/Mihomo YAML, "client-fingerprint" is the uTLS browser fingerprint;
	// "fingerprint" is a TLS certificate SHA-256 pin and must not be used for uTLS.
	if fp := stringField(p, "client-fingerprint"); fp != "" {
		q.Set("fp", fp)
	}
	if alpn := stringSliceField(p, "alpn"); len(alpn) > 0 {
		q.Set("alpn", strings.Join(alpn, ","))
	}
	if boolField(p, "skip-cert-verify") {
		q.Set("allowInsecure", "1")
	}

	if real := subMap(p, "reality-opts"); hasRealityOpts(real) {
		q.Set("security", "reality")
		if pbk := stringField(real, "public-key"); pbk != "" {
			q.Set("pbk", pbk)
		}
		if sid := stringField(real, "short-id"); sid != "" {
			q.Set("sid", sid)
		}
		if spx := stringField(real, "spider-x"); spx != "" {
			q.Set("spx", spx)
		}
	} else if scheme == "trojan" || boolField(p, "tls") {
		q.Set("security", "tls")
	} else {
		q.Set("security", "none")
	}

	if scheme == "vless" {
		if f := stringField(p, "flow"); f != "" {
			q.Set("flow", f)
		}
		if enc := stringField(p, "encryption"); enc != "" {
			q.Set("encryption", enc)
		}
	}

	var cred string
	if scheme == "vless" {
		cred = strings.TrimSpace(stringField(p, "uuid"))
	} else {
		cred = strings.TrimSpace(stringField(p, "password"))
	}

	if useXray && xray.Needs(q) {
		link := buildShareLink(scheme, cred, host, port, q, name)
		xob, _, err := xray.Outbound(link)
		if err != nil {
			return parsedServer{}, err
		}
		if err := validateXrayOutbound(xob, host, port); err != nil {
			return parsedServer{}, err
		}
		return parsedServer{
			name:     name,
			protocol: scheme,
			host:     host,
			port:     port,
			via:      proto.ViaXray,
			xray:     xob,
		}, nil
	}

	if scheme == "vless" {
		if e := q.Get("encryption"); e != "" && !strings.EqualFold(e, "none") {
			return parsedServer{}, errors.New("VLESS encryption не поддерживается sing-box")
		}
	}
	tr, err := transportFromQuery(q)
	if err != nil {
		return parsedServer{}, err
	}
	tls := tlsFromQuery(q, q.Get("security"))
	ob := &outbound{
		Type:       scheme,
		Server:     host,
		ServerPort: port,
		TLS:        tls,
		Transport:  tr,
	}
	if scheme == "vless" {
		ob.UUID = cred
		ob.PacketEncoding = orDefault(stringField(p, "packet-encoding"), "xudp")
		ob.Flow = normalizeSingBoxFlow(q.Get("flow"), tr != nil, tls != nil && tls.Enabled)
	} else {
		ob.Password = cred
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     name,
		protocol: scheme,
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

func clashVMess(p map[string]any, name, host string, port int, useXray bool) (parsedServer, error) {
	netType := strings.ToLower(strings.TrimSpace(stringField(p, "network")))
	var path, hostHdr, serviceName, headerType, mode, authority, seed, extra string
	switch netType {
	case "", "tcp", "raw":
		if httpOpts := subMap(p, "http-opts"); httpOpts != nil {
			netType = "tcp"
			headerType = "http"
			if paths := stringSliceField(httpOpts, "path"); len(paths) > 0 {
				path = paths[0]
			}
			if hdrs := subMap(httpOpts, "headers"); hdrs != nil {
				if hs := mapSliceGetCI(hdrs, "Host"); len(hs) > 0 {
					hostHdr = strings.Join(hs, ",")
				}
			}
		}
	case "ws":
		if ws := subMap(p, "ws-opts"); ws != nil {
			if boolField(ws, "v2ray-http-upgrade") {
				netType = "httpupgrade"
			}
			path = stringField(ws, "path")
			if netType == "ws" {
				if ed := intField(ws, "max-early-data"); ed > 0 && !strings.Contains(path, "ed=") {
					sep := "?"
					if strings.Contains(path, "?") {
						sep = "&"
					}
					path = fmt.Sprintf("%s%sed=%d", orDefault(path, "/"), sep, ed)
				}
			}
			if hdrs := subMap(ws, "headers"); hdrs != nil {
				hostHdr = mapGetCI(hdrs, "Host")
			}
		}
	case "grpc":
		if gs := subMap(p, "grpc-opts"); gs != nil {
			serviceName = orDefault(stringField(gs, "grpc-service-name"), stringField(gs, "service-name"))
			mode = orDefault(stringField(gs, "grpc-mode"), stringField(gs, "mode"))
			authority = orDefault(stringField(gs, "authority"), stringField(gs, "grpc-authority"))
		}
	case "h2":
		if h2 := subMap(p, "h2-opts"); h2 != nil {
			path = stringField(h2, "path")
			if hs := stringSliceField(h2, "host"); len(hs) > 0 {
				hostHdr = strings.Join(hs, ",")
			}
		}
	case "http":
		if httpOpts := subMap(p, "http-opts"); httpOpts != nil {
			netType = "tcp"
			headerType = "http"
			if paths := stringSliceField(httpOpts, "path"); len(paths) > 0 {
				path = paths[0]
			}
			if hdrs := subMap(httpOpts, "headers"); hdrs != nil {
				if hs := mapSliceGetCI(hdrs, "Host"); len(hs) > 0 {
					hostHdr = strings.Join(hs, ",")
				}
			}
		}
	case "httpupgrade":
		if ws := subMap(p, "ws-opts"); ws != nil {
			path = stringField(ws, "path")
			if hdrs := subMap(ws, "headers"); hdrs != nil {
				hostHdr = mapGetCI(hdrs, "Host")
			}
		}
	case "xhttp", "splithttp":
		netType = "xhttp"
		if xs := subMap(p, "xhttp-opts"); xs != nil {
			path = stringField(xs, "path")
			hostHdr = stringField(xs, "host")
			mode = stringField(xs, "mode")
			if ex, ok := xs["extra"]; ok && ex != nil {
				if raw, ok := yamlExtraToJSON(ex); ok {
					extra = raw
				}
			}
		}
	case "kcp":
		if ks := subMap(p, "kcp-opts"); ks != nil {
			seed = stringField(ks, "seed")
			headerType = orDefault(stringField(ks, "header-type"), stringField(ks, "type"))
			if headerType == "" {
				if hdr := subMap(ks, "header"); hdr != nil {
					headerType = stringField(hdr, "type")
				}
			}
		}
	}

	tlsMode := ""
	var pbk, sid, spx string
	if real := subMap(p, "reality-opts"); hasRealityOpts(real) {
		tlsMode = "reality"
		pbk = stringField(real, "public-key")
		sid = stringField(real, "short-id")
		spx = stringField(real, "spider-x")
	} else if boolField(p, "tls") {
		tlsMode = "tls"
	}
	sni := orDefault(stringField(p, "servername"), stringField(p, "sni"))
	if tlsMode == "tls" && sni == "" && hostHdr != "" && !strings.Contains(hostHdr, ",") {
		sni = hostHdr
	}
	spec := vmessSpec{
		name:          name,
		host:          host,
		port:          port,
		uuid:          strings.TrimSpace(stringField(p, "uuid")),
		alterID:       intField(p, "alterId"),
		security:      orDefault(stringField(p, "cipher"), "auto"),
		network:       netType,
		headerType:    headerType,
		hostHeader:    hostHdr,
		path:          path,
		serviceName:   serviceName,
		mode:          mode,
		authority:     authority,
		seed:          seed,
		extra:         extra,
		tls:           tlsMode,
		sni:           sni,
		alpn:          strings.Join(stringSliceField(p, "alpn"), ","),
		fp:            stringField(p, "client-fingerprint"),
		allowInsecure: boolField(p, "skip-cert-verify"),
		pbk:           pbk,
		sid:           sid,
		spx:           spx,
	}
	return buildVMessServer(spec, useXray)
}

func clashSS(p map[string]any, name, host string, port int) (parsedServer, error) {
	ob := &outbound{
		Type:       "shadowsocks",
		Server:     host,
		ServerPort: port,
		Method:     stringField(p, "cipher"),
		Password:   stringField(p, "password"),
	}
	if plugin := strings.ToLower(strings.TrimSpace(stringField(p, "plugin"))); plugin != "" {
		switch plugin {
		case "obfs", "simple-obfs", "obfs-local":
			ob.Plugin = "obfs-local"
			if opts := subMap(p, "plugin-opts"); opts != nil {
				var parts []string
				if m := stringField(opts, "mode"); m != "" {
					parts = append(parts, "obfs="+m)
				}
				if h := stringField(opts, "host"); h != "" {
					parts = append(parts, "obfs-host="+h)
				}
				ob.PluginOpts = strings.Join(parts, ";")
			}
		case "v2ray-plugin":
			ob.Plugin = "v2ray-plugin"
			if opts := subMap(p, "plugin-opts"); opts != nil {
				var parts []string
				if m := stringField(opts, "mode"); m != "" {
					parts = append(parts, "mode="+m)
				}
				if boolField(opts, "tls") {
					parts = append(parts, "tls")
				}
				if h := stringField(opts, "host"); h != "" {
					parts = append(parts, "host="+h)
				}
				if path := stringField(opts, "path"); path != "" {
					parts = append(parts, "path="+path)
				}
				ob.PluginOpts = strings.Join(parts, ";")
			}
		default:
			return parsedServer{}, fmt.Errorf("плагин %s не поддерживается sing-box", plugin)
		}
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     name,
		protocol: "shadowsocks",
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

func clashHysteria2(p map[string]any, name, host string, port int) (parsedServer, error) {
	var portsSpec string
	if ps := stringSliceField(p, "ports"); len(ps) > 0 {
		portsSpec = strings.Join(ps, ",")
	} else {
		portsSpec = stringField(p, "ports")
	}
	ranges := parsePortRanges(portsSpec)
	rangeOnly := false
	if port == 0 && len(ranges) > 0 {
		port = firstPortFromRanges(ranges)
		rangeOnly = true
	}
	tls := &tlsOpts{
		Enabled:    true,
		ServerName: orDefault(stringField(p, "sni"), stringField(p, "servername")),
		Insecure:   boolField(p, "skip-cert-verify"),
		ALPN:       stringSliceField(p, "alpn"),
	}
	if fp := normalizeFingerprint(stringField(p, "client-fingerprint"), false); fp != "" {
		tls.UTLS = &utlsOpts{Enabled: true, Fingerprint: fp}
	}
	ob := &outbound{
		Type:        "hysteria2",
		Server:      host,
		ServerPort:  port,
		ServerPorts: ranges,
		Password:    stringField(p, "password"),
		TLS:         tls,
		rangeOnly:   rangeOnly,
	}
	if len(ranges) > 0 {
		if hop := parseDurationString(stringField(p, "hop-interval")); hop != "" {
			ob.HopInterval = hop
		}
	}
	if up := parseMbps(stringField(p, "up")); up > 0 {
		ob.UpMbps = up
	}
	if down := parseMbps(stringField(p, "down")); down > 0 {
		ob.DownMbps = down
	}
	if o := strings.TrimSpace(stringField(p, "obfs")); o != "" && !strings.EqualFold(o, "none") {
		ob.Obfs = &obfsOpts{Type: o, Password: orDefault(stringField(p, "obfs-password"), stringField(p, "obfs_password"))}
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     name,
		protocol: "hysteria2",
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

func clashTUIC(p map[string]any, name, host string, port int) (parsedServer, error) {
	sni := orDefault(stringField(p, "sni"), stringField(p, "servername"))
	if boolField(p, "disable-sni") {
		sni = ""
	}
	tls := &tlsOpts{
		Enabled:    true,
		ServerName: sni,
		Insecure:   boolField(p, "skip-cert-verify"),
		ALPN:       stringSliceField(p, "alpn"),
	}
	ob := &outbound{
		Type:              "tuic",
		Server:            host,
		ServerPort:        port,
		UUID:              strings.TrimSpace(stringField(p, "uuid")),
		Password:          stringField(p, "password"),
		CongestionControl: normalizeTUICCongestion(orDefault(stringField(p, "congestion-controller"), stringField(p, "congestion-control"))),
		UDPRelayMode:      normalizeTUICRelayMode(stringField(p, "udp-relay-mode")),
		ZeroRTTHandshake:  boolField(p, "reduce-rtt"),
		TLS:               tls,
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     name,
		protocol: "tuic",
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

func clashAnyTLS(p map[string]any, name, host string, port int) (parsedServer, error) {
	tls := &tlsOpts{
		Enabled:    true,
		ServerName: orDefault(stringField(p, "sni"), stringField(p, "servername")),
		Insecure:   boolField(p, "skip-cert-verify"),
		ALPN:       stringSliceField(p, "alpn"),
	}
	if fp := normalizeFingerprint(stringField(p, "client-fingerprint"), false); fp != "" {
		tls.UTLS = &utlsOpts{Enabled: true, Fingerprint: fp}
	}
	minIdle := intField(p, "min-idle-session")
	if minIdle < 0 {
		minIdle = 0
	}
	ob := &outbound{
		Type:                     "anytls",
		Server:                   host,
		ServerPort:               port,
		Password:                 stringField(p, "password"),
		IdleSessionCheckInterval: parseDurationString(stringField(p, "idle-session-check-interval")),
		IdleSessionTimeout:       parseDurationString(stringField(p, "idle-session-timeout")),
		MinIdleSession:           minIdle,
		TLS:                      tls,
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     name,
		protocol: "anytls",
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

func clashWireGuard(p map[string]any, name, host string, port int) (parsedServer, error) {
	privKey, err := validateWGKey(stringField(p, "private-key"))
	if err != nil {
		return parsedServer{}, err
	}
	var addrParts []string
	if v4 := strings.TrimSpace(stringField(p, "ip")); v4 != "" {
		addrParts = append(addrParts, v4)
	}
	if v6 := strings.TrimSpace(stringField(p, "ipv6")); v6 != "" {
		addrParts = append(addrParts, v6)
	}
	if len(addrParts) == 0 {
		addrParts = stringSliceField(p, "address")
	}
	addrs, err := parseWGCIDRs(strings.Join(addrParts, ","))
	if err != nil {
		return parsedServer{}, err
	}

	pubRaw := stringField(p, "public-key")
	pskRaw := orDefault(stringField(p, "pre-shared-key"), stringField(p, "preshared-key"))
	reservedVal := p["reserved"]

	// Mihomo also supports a "peers:" list on wireguard proxies.
	if peers := mapSliceField(p, "peers"); len(peers) > 0 {
		if host == "" {
			host = strings.TrimSpace(stringField(peers[0], "server"))
		}
		if port == 0 {
			port = intField(peers[0], "port")
		}
		if pubRaw == "" {
			pubRaw = stringField(peers[0], "public-key")
		}
		if pskRaw == "" {
			pskRaw = orDefault(stringField(peers[0], "pre-shared-key"), stringField(peers[0], "preshared-key"))
		}
		if reservedVal == nil {
			reservedVal = peers[0]["reserved"]
		}
	}

	if err := validateHostPort(host, port); err != nil {
		return parsedServer{}, err
	}
	pubKey, err := validateWGKey(pubRaw)
	if err != nil {
		return parsedServer{}, err
	}
	var psk string
	if pskRaw != "" {
		if psk, err = validateWGKey(pskRaw); err != nil {
			return parsedServer{}, err
		}
	}
	reserved, err := parseWGReservedAny(reservedVal)
	if err != nil {
		return parsedServer{}, err
	}
	mtu := intField(p, "mtu")
	if mtu < 576 || mtu > 9000 {
		mtu = 0
	}
	ep := buildWGEndpoint(host, port, privKey, pubKey, psk, addrs, reserved, mtu)
	return parsedServer{
		name:     name,
		protocol: "wireguard",
		host:     host,
		port:     port,
		via:      proto.ViaSingBox,
		rawOut:   ep,
	}, nil
}

func clashSocks(p map[string]any, name, host string, port int) (parsedServer, error) {
	ob := &outbound{
		Type:       "socks",
		Server:     host,
		ServerPort: port,
		Version:    "5",
		Username:   stringField(p, "username"),
		Password:   stringField(p, "password"),
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     name,
		protocol: "socks",
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

func subMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	sub, _ := m[key].(map[string]any)
	return sub
}

// hasRealityOpts reports whether a Clash YAML reality-opts mapping carries at
// least one non-empty value; an empty "reality-opts: {}" must not override tls.
func hasRealityOpts(real map[string]any) bool {
	if len(real) == 0 {
		return false
	}
	for _, v := range real {
		if v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
			return true
		}
	}
	return false
}

// yamlExtraToJSON turns Clash xhttp-opts.extra (either a pre-encoded JSON
// object string or a YAML mapping that may hold non-string keys) into a JSON
// object string for Xray.
func yamlExtraToJSON(v any) (string, bool) {
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "{") && json.Valid([]byte(s)) {
			return s, true
		}
		return "", false
	}
	raw, err := json.Marshal(normalizeYAMLJSON(v))
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(s, "{") {
		return "", false
	}
	return s, true
}

func normalizeYAMLJSON(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeYAMLJSON(val)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeYAMLJSON(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeYAMLJSON(item)
		}
		return out
	default:
		return v
	}
}

func mapGetCI(m map[string]any, key string) string {
	if v := strings.TrimSpace(stringField(m, key)); v != "" {
		return v
	}
	for k := range m {
		if strings.EqualFold(k, key) {
			if v := strings.TrimSpace(stringField(m, k)); v != "" {
				return v
			}
		}
	}
	return ""
}

func mapSliceGetCI(m map[string]any, key string) []string {
	if s := stringSliceField(m, key); len(s) > 0 {
		return s
	}
	for k := range m {
		if strings.EqualFold(k, key) {
			if s := stringSliceField(m, k); len(s) > 0 {
				return s
			}
		}
	}
	return nil
}

func buildShareLink(scheme, user, host string, port int, q url.Values, name string) string {
	hostPort := fmt.Sprintf("%s:%d", host, port)
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		hostPort = fmt.Sprintf("[%s]:%d", host, port)
	}
	u := url.URL{
		Scheme:   scheme,
		User:     url.User(user),
		Host:     hostPort,
		RawQuery: q.Encode(),
		Fragment: name,
	}
	return u.String()
}
