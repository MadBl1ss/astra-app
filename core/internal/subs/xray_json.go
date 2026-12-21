package subs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"strelka/internal/xray"
	"strelka/proto"
)

// xrayIgnoredProtocols are non-proxy built-in Xray outbounds that appear in
// full client configs alongside proxy servers.
var xrayIgnoredProtocols = map[string]bool{
	"freedom":   true,
	"blackhole": true,
	"dns":       true,
	"loopback":  true,
}

// xraySupportedProtocols are the proxy protocols Xray can dial for a server.
var xraySupportedProtocols = map[string]bool{
	"vless":       true,
	"vmess":       true,
	"trojan":      true,
	"shadowsocks": true,
	"socks":       true,
	"wireguard":   true,
	"hysteria":    true,
}

type xrayConfigDoc struct {
	remarks   string
	outbounds []map[string]any
}

// parseXrayJSON parses Xray subscription bodies in all common shapes:
//   - an array of full Xray configs with "remarks" and "outbounds" (INCY/Happ),
//   - a single full Xray config with "outbounds",
//   - an array of bare Xray outbounds, or a single bare Xray outbound.
//
// Any auxiliary outbounds referenced via streamSettings.sockopt.dialerProxy
// (such as a fragment freedom outbound) are attached to the server's XrayExtra
// and re-tagged uniquely per server in assembleServers.
func parseXrayJSON(text, prefix string, used map[string]int, useXray bool) ([]Server, []Skipped) {
	docs := extractXrayDocs(text)
	var good []parsedServer
	skipped := map[string]int{}
	seq := 0

	for _, doc := range docs {
		byTag := map[string]map[string]any{}
		dialTargets := map[string]bool{}
		for _, ob := range doc.outbounds {
			tag := strings.TrimSpace(stringField(ob, "tag"))
			if tag != "" {
				byTag[tag] = ob
			}
			p := strings.ToLower(strings.TrimSpace(stringField(ob, "protocol")))
			if p != "" && !xrayIgnoredProtocols[p] {
				for _, dp := range xrayDialerProxies(ob) {
					if dp != "" && dp != tag {
						dialTargets[dp] = true
					}
				}
			}
		}

		// Collect candidate proxy outbounds in this config document.
		var allProxies []map[string]any
		var candidates []map[string]any
		for _, ob := range doc.outbounds {
			p := strings.ToLower(strings.TrimSpace(stringField(ob, "protocol")))
			if p == "" || xrayIgnoredProtocols[p] {
				continue
			}
			allProxies = append(allProxies, ob)
			// In a single-server config (remarks set), an intermediate relay
			// outbound referenced only via dialerProxy is carried in XrayExtra
			// rather than duplicated as a standalone server.
			if doc.remarks != "" && len(doc.outbounds) > 1 {
				if tag := strings.TrimSpace(stringField(ob, "tag")); tag != "" && dialTargets[tag] {
					continue
				}
			}
			candidates = append(candidates, ob)
		}
		if len(candidates) == 0 && len(allProxies) > 0 {
			// Every proxy was targeted via a dialerProxy cycle; keep the first
			// outbound as the entry point and let collectXrayDialerChain break the cycle.
			candidates = allProxies[:1]
		}

		for _, rawOb := range candidates {
			seq++
			if !useXray {
				skipped["нужен движок Xray для этого конфига"]++
				continue
			}
			ob := deepCloneMap(rawOb)
			p := strings.ToLower(strings.TrimSpace(stringField(ob, "protocol")))
			if !xraySupportedProtocols[p] {
				skipped[fmt.Sprintf("протокол %s не поддерживается", p)]++
				continue
			}
			host, port, err := xrayHostPort(p, ob)
			if err != nil {
				skipped[err.Error()]++
				continue
			}
			cleanXrayOutbound(p, ob)
			if err := validateXrayOutbound(ob, host, port); err != nil {
				skipped[err.Error()]++
				continue
			}

			extras, err := collectXrayDialerChain(ob, byTag)
			if err != nil {
				skipped[err.Error()]++
				continue
			}
			remarks := doc.remarks
			if remarks == "" {
				remarks = strings.TrimSpace(stringField(ob, "remarks"))
			}
			name := xrayDisplayName(remarks, stringField(ob, "tag"), len(candidates), host, port)
			outProto := p
			if outProto == "hysteria" {
				outProto = "hysteria2"
			}
			good = append(good, parsedServer{
				name:      name,
				protocol:  outProto,
				host:      host,
				port:      port,
				via:       proto.ViaXray,
				xray:      ob,
				xrayExtra: extras,
				n:         seq,
			})
		}
	}

	return assembleServers(good, skipped, prefix, used)
}

func extractXrayDocs(text string) []xrayConfigDoc {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "[") {
		var arr []map[string]any
		if json.Unmarshal([]byte(text), &arr) != nil {
			return nil
		}
		var docs []xrayConfigDoc
		var bare []map[string]any
		for _, item := range arr {
			if obs := mapSliceField(item, "outbounds"); len(obs) > 0 {
				docs = append(docs, xrayConfigDoc{
					remarks:   strings.TrimSpace(stringField(item, "remarks")),
					outbounds: obs,
				})
			} else if stringField(item, "protocol") != "" {
				bare = append(bare, item)
			}
		}
		if len(bare) > 0 {
			docs = append(docs, xrayConfigDoc{outbounds: bare})
		}
		return docs
	}

	var obj map[string]any
	if json.Unmarshal([]byte(text), &obj) != nil {
		return nil
	}
	if obs := mapSliceField(obj, "outbounds"); len(obs) > 0 {
		return []xrayConfigDoc{{
			remarks:   strings.TrimSpace(stringField(obj, "remarks")),
			outbounds: obs,
		}}
	}
	if stringField(obj, "protocol") != "" {
		return []xrayConfigDoc{{
			remarks:   strings.TrimSpace(stringField(obj, "remarks")),
			outbounds: []map[string]any{obj},
		}}
	}
	return nil
}

func xrayDisplayName(remarks, tag string, count int, host string, port int) string {
	remarks = strings.TrimSpace(remarks)
	tag = strings.TrimSpace(tag)
	generic := tag == "" || strings.EqualFold(tag, "proxy") || strings.EqualFold(tag, "outbound") || strings.EqualFold(tag, "out")
	if remarks != "" {
		if count <= 1 || generic || strings.Contains(tag, remarks) {
			return remarks
		}
		return remarks + " " + tag
	}
	if tag != "" && !generic {
		return tag
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func xrayHostPort(protocol string, ob map[string]any) (string, int, error) {
	settings, _ := ob["settings"].(map[string]any)
	if settings == nil {
		return "", 0, errors.New("в конфиге Xray нет настроек сервера")
	}
	switch protocol {
	case "vless", "vmess":
		vnext := mapSliceField(settings, "vnext")
		if len(vnext) == 0 {
			return "", 0, errors.New("в конфиге Xray нет адреса сервера")
		}
		return strings.TrimSpace(stringField(vnext[0], "address")), intField(vnext[0], "port"), nil
	case "trojan", "shadowsocks", "socks":
		srvs := mapSliceField(settings, "servers")
		if len(srvs) == 0 {
			return "", 0, errors.New("в конфиге Xray нет адреса сервера")
		}
		return strings.TrimSpace(stringField(srvs[0], "address")), intField(srvs[0], "port"), nil
	case "wireguard":
		peers := mapSliceField(settings, "peers")
		if len(peers) == 0 {
			return "", 0, errors.New("в конфиге WireGuard нет пира")
		}
		ep := strings.TrimSpace(stringField(peers[0], "endpoint"))
		h, pStr, err := net.SplitHostPort(ep)
		if err != nil {
			return "", 0, errors.New("некорректный endpoint WireGuard")
		}
		p, err := strconv.Atoi(pStr)
		if err != nil {
			return "", 0, errors.New("некорректный порт WireGuard")
		}
		return h, p, nil
	case "hysteria":
		return strings.TrimSpace(stringField(settings, "address")), intField(settings, "port"), nil
	default:
		return "", 0, fmt.Errorf("протокол %s не поддерживается", protocol)
	}
}

func cleanXrayOutbound(protocol string, ob map[string]any) {
	// Strip platform-specific dialer bindings imported from Linux/Android/router
	// panels, and remove allowInsecure which Xray 26+ rejects unconditionally
	// (including inside xhttpSettings.extra.downloadSettings).
	delete(ob, "sendThrough")
	if ss, _ := ob["streamSettings"].(map[string]any); ss != nil {
		cleanXrayStreamSettings(ss)
	}

	settings, _ := ob["settings"].(map[string]any)
	if settings == nil {
		return
	}
	// Xray requires integer uint16 ports; some panels emit string ports ("443").
	for _, listKey := range []string{"vnext", "servers"} {
		if items, ok := settings[listKey].([]any); ok {
			for _, raw := range items {
				if m, ok := raw.(map[string]any); ok {
					if _, hasPort := m["port"]; hasPort {
						if p := intField(m, "port"); p > 0 {
							m["port"] = p
						}
					}
				}
			}
		}
	}

	if protocol == "hysteria" {
		if _, hasPort := settings["port"]; hasPort {
			if p := intField(settings, "port"); p > 0 {
				settings["port"] = p
			}
		}
		return
	}
	if protocol != "vless" {
		return
	}
	ss, _ := ob["streamSettings"].(map[string]any)
	netType := strings.ToLower(strings.TrimSpace(stringField(ss, "network")))
	sec := strings.ToLower(strings.TrimSpace(stringField(ss, "security")))
	vnext, _ := settings["vnext"].([]any)
	for _, rawV := range vnext {
		v, _ := rawV.(map[string]any)
		if v == nil {
			continue
		}
		users, _ := v["users"].([]any)
		for _, rawU := range users {
			u, _ := rawU.(map[string]any)
			if u == nil {
				continue
			}
			enc := strings.TrimSpace(stringField(u, "encryption"))
			if enc == "" || strings.EqualFold(enc, "none") {
				enc = "none"
				u["encryption"] = enc
			}
			if f := xray.NormalizeFlow(stringField(u, "flow"), netType, sec, enc); f != "" {
				u["flow"] = f
			} else {
				delete(u, "flow")
			}
		}
	}
}

// cleanXrayStreamSettings removes tlsSettings.allowInsecure and foreign
// sockopt.mark / sockopt.interface anywhere under streamSettings (including
// xhttpSettings.extra.downloadSettings).
func cleanXrayStreamSettings(v any) {
	switch x := v.(type) {
	case map[string]any:
		if ts, ok := x["tlsSettings"].(map[string]any); ok {
			delete(ts, "allowInsecure")
		}
		if dl, ok := x["downloadSettings"].(map[string]any); ok {
			if _, hasPort := dl["port"]; hasPort {
				if p := intField(dl, "port"); p > 0 {
					dl["port"] = p
				}
			}
		}
		if so, ok := x["sockopt"].(map[string]any); ok {
			delete(so, "interface")
			delete(so, "mark")
		}
		for _, child := range x {
			cleanXrayStreamSettings(child)
		}
	case []any:
		for _, item := range x {
			cleanXrayStreamSettings(item)
		}
	}
}

func xrayHasCustomDialSettings(ob map[string]any) bool {
	if settings, _ := ob["settings"].(map[string]any); len(settings) > 0 {
		return true
	}
	if ss, _ := ob["streamSettings"].(map[string]any); len(ss) > 0 {
		return true
	}
	return false
}

// visitXraySockopts calls fn for every sockopt map inside streamSettings
// (top-level streamSettings.sockopt as well as nested downloadSettings.sockopt)
// in deterministic key order so XrayExtra ordering stays stable across refreshes.
func visitXraySockopts(v any, fn func(so map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		if so, ok := x["sockopt"].(map[string]any); ok {
			fn(so)
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			if k != "sockopt" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			visitXraySockopts(x[k], fn)
		}
	case []any:
		for _, item := range x {
			visitXraySockopts(item, fn)
		}
	}
}

func xrayDialerProxies(ob map[string]any) []string {
	var out []string
	visitXraySockopts(ob["streamSettings"], func(so map[string]any) {
		if dp := strings.TrimSpace(stringField(so, "dialerProxy")); dp != "" {
			out = append(out, dp)
		}
	})
	return out
}

// collectXrayDialerChain walks all sockopt.dialerProxy references inside a
// single Xray config document (both top-level streamSettings.sockopt and nested
// xhttpSettings.extra.downloadSettings.sockopt) and returns referenced auxiliary
// outbounds (e.g. a fragment freedom outbound or intermediate proxy relay).
// Shared DAG targets are emitted once while keeping all references intact;
// dangling or cyclic references are cleared so Xray never fails or loops at
// dial time. Intermediate proxy relays are cleaned, normalized, and validated
// just like entry outbounds.
func collectXrayDialerChain(root map[string]any, byTag map[string]map[string]any) ([]xrayAuxOutbound, error) {
	rootTag := strings.TrimSpace(stringField(root, "tag"))
	inStack := map[string]bool{}
	if rootTag != "" {
		inStack[rootTag] = true
	}
	added := map[string]bool{}
	var extras []xrayAuxOutbound
	var walkErr error

	var walk func(cur map[string]any)
	walk = func(cur map[string]any) {
		if walkErr != nil {
			return
		}
		visitXraySockopts(cur["streamSettings"], func(so map[string]any) {
			if walkErr != nil {
				return
			}
			dp := strings.TrimSpace(stringField(so, "dialerProxy"))
			if dp == "" {
				return
			}
			target, ok := byTag[dp]
			if dp == "direct" && (!ok || !xrayHasCustomDialSettings(target)) {
				// Plain "direct" resolves to xray.Build's built-in freedom outbound.
				so["dialerProxy"] = dp
				return
			}
			if !ok || inStack[dp] {
				// Drop dangling tags and break cycles (self-loop or ancestor back-edge).
				delete(so, "dialerProxy")
				return
			}
			so["dialerProxy"] = dp
			if added[dp] {
				// Shared auxiliary outbound already collected (e.g. both main and
				// downloadSettings point to the same fragment outbound).
				return
			}
			added[dp] = true
			dep := deepCloneMap(target)
			depProto := strings.ToLower(strings.TrimSpace(stringField(dep, "protocol")))
			cleanXrayOutbound(depProto, dep)
			if xrayIgnoredProtocols[depProto] {
				if ss, _ := dep["streamSettings"].(map[string]any); ss != nil {
					if err := validateXrayStreamSettings(ss, 0); err != nil {
						walkErr = err
						return
					}
				}
			} else {
				if depProto == "" {
					walkErr = errors.New("в конфиге Xray нет протокола")
					return
				}
				if !xraySupportedProtocols[depProto] {
					walkErr = fmt.Errorf("протокол %s не поддерживается", depProto)
					return
				}
				depHost, depPort, err := xrayHostPort(depProto, dep)
				if err != nil {
					walkErr = err
					return
				}
				if err := validateXrayOutbound(dep, depHost, depPort); err != nil {
					walkErr = err
					return
				}
			}
			extras = append(extras, xrayAuxOutbound{origTag: dp, ob: dep})
			inStack[dp] = true
			walk(dep)
			delete(inStack, dp)
		})
	}
	walk(root)
	if walkErr != nil {
		return nil, walkErr
	}
	return extras, nil
}

// xrayJSONImprovesLinks reports whether an Xray JSON subscription served to a
// fallback User-Agent (v2rayN/Happ) is a clean upgrade over plain share links
// served to "sing-box": it must add Xray-only anti-DPI or relay settings
// (dialerProxy chains such as fragment, or streamSettings.finalmask), keep at
// least as many usable servers without dropping any protocol present in the
// links, and not flatten multi-outbound balancer groups into duplicated entries.
func xrayJSONImprovesLinks(xrBody string, links []string) bool {
	linkSrvs, _ := ParseLinks(links, "", ReservedTags(), true)
	if len(linkSrvs) == 0 {
		return false
	}
	docs := extractXrayDocs(xrBody)
	if len(docs) == 0 {
		return false
	}
	xrSrvs, _ := parseXrayJSON(xrBody, "", ReservedTags(), true)
	if len(xrSrvs) < len(linkSrvs) {
		return false
	}
	// Reject balancer-style configs that duplicate servers across multi-outbound
	// AUTO/failover documents (e.g. 90 clean links expanding into 366 proxies).
	if len(xrSrvs) > len(docs) && len(xrSrvs) > len(linkSrvs) {
		return false
	}
	linkProtos := map[string]int{}
	for _, s := range linkSrvs {
		linkProtos[s.Protocol]++
	}
	xrProtos := map[string]int{}
	for _, s := range xrSrvs {
		xrProtos[s.Protocol]++
	}
	for p, n := range linkProtos {
		if xrProtos[p] < n {
			return false
		}
	}
	return countXrayDPI(xrSrvs) > countXrayDPI(linkSrvs)
}

func countXrayDPI(srvs []Server) int {
	n := 0
	for _, s := range srvs {
		if len(s.XrayExtra) > 0 || xrayHasFinalmask(s.Xray) {
			n++
		}
	}
	return n
}

func xrayHasFinalmask(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var ob struct {
		StreamSettings struct {
			Finalmask json.RawMessage `json:"finalmask"`
		} `json:"streamSettings"`
	}
	if json.Unmarshal(raw, &ob) != nil {
		return false
	}
	fm := bytes.TrimSpace(ob.StreamSettings.Finalmask)
	return len(fm) > 0 && string(fm) != "null" && string(fm) != "{}"
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func intField(m map[string]any, key string) int {
	if m == nil {
		return 0
	}
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case uint64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func boolField(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return isTruthy(x)
	default:
		return false
	}
}

func mapSliceField(m map[string]any, key string) []map[string]any {
	if m == nil {
		return nil
	}
	raw, ok := m[key].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if mm, ok := item.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

func stringSliceField(m map[string]any, key string) []string {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		return splitCleanCSV(x)
	case []string:
		var out []string
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		var out []string
		for _, item := range x {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}
