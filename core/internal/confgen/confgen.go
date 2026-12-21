// Package confgen builds the engine's config. The old tray edited
// config.json in place; here it is assembled from scratch every time, from
// the built-in template, the profile and the settings, and nobody edits the
// result by hand.
//
// What the template changes against the old package/config.json:
//   - no "auto" group, and no "direct" inside the "proxy" selector: with the
//     kill switch in mind, "VPN on" must never quietly mean "direct";
//   - the selector interrupts open connections when the server changes;
//   - the TUN is named "Strelka", has an IPv6 address and strict_route;
//   - the log goes to stderr, where the daemon reads it;
//   - no web panel;
//   - the Xray helper is exempted by its full path, not by the name
//     "xray.exe" that any program could take;
//   - programs of the direct list go before the sniffer (direct-early).
//     The sniffer holds a new TCP connection for up to 300 ms waiting for
//     its first bytes, and a protocol where the server speaks first (game
//     boosters, mail, databases) waits all of it, every time. A program that
//     goes direct whatever site it talks to needs no sniffing. Its DNS still
//     goes after the sniffer, to be answered by the engine.
package confgen

import (
	"bytes"
	"context"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"strelka/internal/runx"
	"strelka/internal/xray"
	"strelka/proto"
)

//go:embed assets/template.json assets/rules/*.srs
var assets embed.FS

// The Clash API's names for the two modes. Both appear in the template's
// clash_mode rules so sing-box always registers both in mode-list, even when
// started with default_mode "Global" (otherwise switching to "Rule" at
// runtime is silently ignored).
const (
	ClashRule   = "Rule"
	ClashGlobal = "Global"

	// SelectorTag is the one group every routed connection goes through.
	SelectorTag = "proxy"
	// DirectTag is the outbound that leaves past the VPN.
	DirectTag = "direct"
	// TUNName is the adapter the engine creates. The network monitor must
	// not take its routes for a way out.
	TUNName = "Strelka"
	// DevProxyPort is the local proxy of a daemon run without TUN.
	DevProxyPort = 20808
	// GateTag is the inbound the daemon measures servers through, see Gate.
	GateTag = "gate-in"

	// WSLHostRegex matches host-side WSL helpers and Ubuntu launchers.
	// WSL2 NAT traffic enters the TUN through WinNAT without any Windows
	// socket owner (matched by the inverted process rule), while mirrored
	// mode, WSL1 and DNS tunneling can surface under these executables.
	WSLHostRegex = `(?i)(?:^|[\\/])(wsl|wslhost|wslrelay|wslservice|ubuntu[0-9]*|vmmem(wsl)?)(\.exe)?$`
)

var wslHostRE = regexp.MustCompile(WSLHostRegex)

// IsWSLHost reports whether name or path belongs to a WSL host binary.
func IsWSLHost(name string) bool { return wslHostRE.MatchString(name) }

// ClashMode maps the protocol's mode to the Clash API's.
func ClashMode(mode string) string {
	if mode == proto.ModeGlobal {
		return ClashGlobal
	}
	return ClashRule
}

// ErrNoServers is returned for a profile without servers. There is no
// config for it: a selector needs at least one member, and the only member
// that needs no server is "direct".
var ErrNoServers = errors.New("no servers")

// Server is one server as the config needs it.
type Server struct {
	ID string
	// Outbound is the sing-box outbound; unused when XrayPort is set.
	Outbound json.RawMessage
	// XrayPort is the local SOCKS port of a server that goes through Xray.
	XrayPort int
}

// Gate is a local proxy for the daemon's own speed tests. Its user name
// says which server a connection takes, so any server can be measured
// while the selected one carries the user's traffic, and nothing else on
// the machine can use it: the password is a fresh secret every start.
type Gate struct {
	Port     int
	Password string
}

// GateUser is the user name that takes a server at the gate: the id in hex,
// since an id may hold characters a proxy login cannot.
func GateUser(id string) string { return hex.EncodeToString([]byte(id)) }

// gate is the inbound and the route rules of a Gate: one rule per server,
// then a refusal, so that a connection there never takes the user's route.
// The rules go first: they look at nothing but the inbound and the user.
func gate(g *Gate, servers []Server) (inbound map[string]any, rules []any) {
	users := make([]any, 0, len(servers))
	rules = make([]any, 0, len(servers)+1)
	for _, s := range servers {
		user := GateUser(s.ID)
		users = append(users, map[string]any{"username": user, "password": g.Password})
		rules = append(rules, map[string]any{"inbound": []any{GateTag}, "auth_user": []any{user}, "outbound": s.ID})
	}
	rules = append(rules, map[string]any{"inbound": []any{GateTag}, "action": "reject"})
	inbound = map[string]any{"type": "mixed", "tag": GateTag, "listen": "127.0.0.1", "listen_port": g.Port, "users": users}
	return inbound, rules
}

// Input is everything a config depends on.
type Input struct {
	Servers  []Server
	Selected string // falls back to the first server
	Mode     string // proto.ModeRule | proto.ModeGlobal

	IPv6        string // proto.IPv6Tunnel: IPv6 goes into the TUN; proto.IPv6Block: IPv4 only
	StrictRoute bool
	// SmartDNS changes the resolver in Rule mode. Split is the default; only
	// an explicit protected setting routes unmatched public queries through
	// the VPN resolver.
	SmartDNS string
	// DNSServer selects the DoH resolver used by dns-proxy (preset name or
	// custom https:// URL); empty falls back to Cloudflare 1.1.1.1.
	DNSServer string
	// RouteWSL sends WSL traffic through the VPN in Smart mode: kernel-
	// forwarded WSL2 packets that arrive on the TUN without a Windows socket
	// owner, plus WSL host helpers. Ignored when NoTUN is set.
	RouteWSL bool
	// LocalProxyPort adds a mixed (HTTP + SOCKS) proxy on 127.0.0.1; 0 is off.
	LocalProxyPort int
	// NoTUN leaves the TUN out: the development mode that needs no admin
	// rights and does not fight a VPN already running on the machine.
	NoTUN bool

	// XrayMatch is the regular expression for the Xray helper's full path
	// (see ExactPath); empty drops the exemption rule.
	XrayMatch string

	// SelfMatch (the daemon's own full path, see ExactPath) and SelfHosts
	// send the daemon's requests to those hosts past the VPN, whatever the
	// mode: it asks the geo service where the computer is, and through the
	// VPN the answer would be the server's country. Both conditions hold at
	// once, so a browser on the same site goes the usual way. Either one
	// empty drops the rule.
	SelfMatch string
	SelfHosts []string

	Controller string // Clash API address, host:port
	Secret     string
	// Gate is the proxy the daemon's speed tests go through; nil leaves it
	// out. Like the Clash API it is per start.
	Gate *Gate
}

// ExactPath is a process_path_regex that matches exactly one file. On
// Windows the comparison ignores case: the system reports a process's path
// with the casing on disk, which need not be the one the daemon was given.
func ExactPath(path string) string {
	if path == "" {
		return ""
	}
	re := "^" + regexp.QuoteMeta(path) + "$"
	if runtime.GOOS == "windows" {
		re = "(?i)" + re
	}
	return re
}

// Build assembles config.json.
func Build(in Input) ([]byte, error) {
	if len(in.Servers) == 0 {
		return nil, ErrNoServers
	}
	raw, err := assets.ReadFile("assets/template.json")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	// Keep numbers as written; float64 would turn 9000 into 9e+03.
	dec.UseNumber()
	var cfg map[string]any
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("template: %w", err)
	}

	localProxy := in.LocalProxyPort
	if in.NoTUN && localProxy == 0 {
		localProxy = DevProxyPort
	}

	// Inbounds.
	var inbounds []any
	for _, item := range cfg["inbounds"].([]any) {
		ib := item.(map[string]any)
		switch marker(ib) {
		case "tun":
			if in.NoTUN {
				continue
			}
			if in.IPv6 == proto.IPv6Block {
				// With strict_route an address family the TUN does not carry
				// is unreachable, which is the point.
				ib["address"] = firstOnly(ib["address"])
			}
			ib["strict_route"] = in.StrictRoute
		case "local-proxy":
			if localProxy == 0 {
				continue
			}
			ib["listen_port"] = localProxy
		}
		inbounds = append(inbounds, ib)
	}
	var gateRules []any
	if in.Gate != nil {
		var ib map[string]any
		ib, gateRules = gate(in.Gate, in.Servers)
		inbounds = append(inbounds, ib)
	}
	cfg["inbounds"] = inbounds

	// Outbounds: the selector, the servers, direct. WireGuard lives in
	// top-level "endpoints" since sing-box 1.11, while its tag still participates
	// in the selector and gate rules.
	selected := in.Servers[0].ID
	tags := make([]any, 0, len(in.Servers))
	servers := make([]any, 0, len(in.Servers))
	var endpoints []any
	for _, s := range in.Servers {
		if s.ID == in.Selected {
			selected = s.ID
		}
		tags = append(tags, s.ID)
		if s.XrayPort > 0 {
			servers = append(servers, xray.SocksTo(s.ID, s.XrayPort))
			continue
		}
		if len(s.Outbound) == 0 {
			return nil, fmt.Errorf("server %s has no outbound", s.ID)
		}
		if isEndpoint(s.Outbound) {
			endpoints = append(endpoints, s.Outbound)
			continue
		}
		servers = append(servers, s.Outbound)
	}
	var outbounds []any
	for _, item := range cfg["outbounds"].([]any) {
		ob := item.(map[string]any)
		if ob["tag"] == SelectorTag {
			ob["outbounds"] = tags
			ob["default"] = selected
			outbounds = append(outbounds, ob)
			outbounds = append(outbounds, servers...)
			continue
		}
		outbounds = append(outbounds, ob)
	}
	cfg["outbounds"] = outbounds
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}

	// Keep Global ahead of Smart-only exceptions, so a live mode switch
	// works in either direction. Server bootstrap and direct-dns stay first,
	// and smart-local stays ahead of vpn-dns in both policies so LAN names
	// still resolve locally for browsers in the VPN list.
	dns := cfg["dns"].(map[string]any)
	dnsCfg, ok := proto.ParseDNSServer(in.DNSServer)
	if !ok {
		dnsCfg, _ = proto.ParseDNSServer(proto.DNSCloudflare)
	}
	serversList := dns["servers"].([]any)
	for _, item := range serversList {
		srv := item.(map[string]any)
		if srv["tag"] != "dns-proxy" {
			continue
		}
		srv["server"] = dnsCfg.Host
		if dnsCfg.Port > 0 && dnsCfg.Port != 443 {
			srv["server_port"] = dnsCfg.Port
		} else {
			delete(srv, "server_port")
		}
		if dnsCfg.Path != "" && dnsCfg.Path != "/dns-query" {
			srv["path"] = dnsCfg.Path
		} else {
			delete(srv, "path")
		}
		// Resolve domain-based DoH hosts through a dedicated IP-based DoH
		// bootstrap server over the VPN so the DoH domain never leaks to local
		// ISP DNS, cannot be poisoned locally, and never hits a loopback (even
		// with WireGuard or Protected DNS).
		if !dnsCfg.IsIP {
			srv["domain_resolver"] = "dns-bootstrap"
		} else {
			delete(srv, "domain_resolver")
		}
	}
	if !dnsCfg.IsIP {
		serversList = append(serversList, map[string]any{
			"type":   "https",
			"tag":    "dns-bootstrap",
			"detour": SelectorTag,
			"server": "1.1.1.1",
		})
		dns["servers"] = serversList
	}
	finalDNS := "dns-direct"
	if in.SmartDNS == proto.SmartDNSProtected {
		finalDNS = "dns-proxy"
	}
	dns["final"] = finalDNS
	var dnsRules []any
	for _, item := range dns["rules"].([]any) {
		r := item.(map[string]any)
		switch marker(r) {
		case "smart-local":
			// Kept in both policies: hosts, mDNS, local names and private
			// reverse lookups must resolve locally even for VPN processes.
		case "smart-default":
			r["server"] = finalDNS
		case "wsl":
			if !in.RouteWSL || in.NoTUN {
				continue
			}
		case "wsl-host":
			if !in.RouteWSL || in.NoTUN {
				continue
			}
			r["process_path_regex"] = []any{WSLHostRegex}
		}
		dnsRules = append(dnsRules, r)
	}
	dns["rules"] = dnsRules

	// Route rules that depend on the input.
	route := cfg["route"].(map[string]any)
	rules := gateRules
	for _, item := range route["rules"].([]any) {
		r := item.(map[string]any)
		switch marker(r) {
		case "xray":
			if in.XrayMatch == "" {
				continue
			}
			r["process_path_regex"] = []any{in.XrayMatch}
		case "self":
			if in.SelfMatch == "" || len(in.SelfHosts) == 0 {
				continue
			}
			r["process_path_regex"] = []any{in.SelfMatch}
			hosts := make([]any, len(in.SelfHosts))
			for i, h := range in.SelfHosts {
				hosts[i] = h
			}
			r["domain"] = hosts
		case "local-proxy":
			if localProxy == 0 {
				continue
			}
		case "direct-early":
			if in.NoTUN {
				continue // it is about the TUN's connections and names its inbound
			}
		case "wsl":
			if !in.RouteWSL || in.NoTUN {
				continue
			}
		case "wsl-host":
			if !in.RouteWSL || in.NoTUN {
				continue
			}
			r["process_path_regex"] = []any{WSLHostRegex}
		}
		rules = append(rules, r)
	}
	route["rules"] = rules

	api := cfg["experimental"].(map[string]any)["clash_api"].(map[string]any)
	api["external_controller"] = in.Controller
	api["secret"] = in.Secret
	api["default_mode"] = ClashMode(in.Mode)

	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// marker reads and removes the template's "_strelka" note from an item.
func marker(item map[string]any) string {
	m, _ := item["_strelka"].(string)
	delete(item, "_strelka")
	return m
}

func firstOnly(v any) any {
	if list, ok := v.([]any); ok && len(list) > 1 {
		return list[:1]
	}
	return v
}

// isEndpoint reports whether a sing-box server JSON belongs in top-level
// "endpoints" (such as WireGuard in sing-box 1.11+) rather than "outbounds".
func isEndpoint(raw json.RawMessage) bool {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return false
	}
	return head.Type == "wireguard"
}

// AutoListSource describes one built-in auto-list and where fresh compiled
// copies (.srs) are published.
type AutoListSource struct {
	Tag string
	URL string
}

// AutoListSources returns the auto-lists the daemon keeps up to date on disk.
func AutoListSources() []AutoListSource {
	return []AutoListSource{
		{Tag: "itdog-inside", URL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/russia_inside.srs"},
		{Tag: "itdog-google-ai", URL: "https://github.com/itdoginfo/allow-domains/releases/latest/download/google_ai.srs"},
	}
}

// AutoLists are the tags of the auto-lists kept in rules/.
func AutoLists() []string {
	srcs := AutoListSources()
	out := make([]string, len(srcs))
	for i, s := range srcs {
		out[i] = s.Tag
	}
	return out
}

// ValidSRS reports whether raw begins with sing-box's binary rule-set header.
func ValidSRS(raw []byte) bool {
	return len(raw) >= 4 && raw[0] == 'S' && raw[1] == 'R' && raw[2] == 'S' && raw[3] >= 1 && raw[3] <= 16
}

// AutoListFile is where a compiled auto-list lives on disk.
func AutoListFile(rulesDir, tag string) string { return filepath.Join(rulesDir, tag+".srs") }

// WriteAutoLists puts the built-in copies of the auto lists into rulesDir
// unless they are already there. sing-box loads them before its first
// download, so the VPN starts even when GitHub is unreachable.
func WriteAutoLists(rulesDir string) error {
	if err := os.MkdirAll(rulesDir, 0o700); err != nil {
		return err
	}
	for _, tag := range AutoLists() {
		path := AutoListFile(rulesDir, tag)
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		raw, err := assets.ReadFile("assets/rules/" + tag + ".srs")
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Check runs "sing-box check" on a config. dataDir is the engine's working
// folder: the config names its rule-set files relative to it.
func Check(ctx context.Context, exe, configPath, dataDir string) error {
	out, err := run(ctx, 30*time.Second, exe, dataDir, "check", "-c", configPath, "-D", dataDir, "--disable-color")
	if err != nil {
		return fmt.Errorf("sing-box check: %w: %s", err, lastLine(out))
	}
	return nil
}

// MatchAutoList asks the engine whether a domain or an IP is in a compiled
// rule-set file.
func MatchAutoList(ctx context.Context, exe, srsPath, target string) (bool, error) {
	out, err := run(ctx, 10*time.Second, exe, filepath.Dir(srsPath), "rule-set", "match", "-f", "binary", srsPath, target, "--disable-color")
	if err != nil {
		return false, fmt.Errorf("sing-box rule-set match: %w: %s", err, lastLine(out))
	}
	// A hit is reported as "match rules.[0]: ..."; a miss prints nothing.
	return bytes.Contains(out, []byte("match rules")), nil
}

// CountAutoList counts the entries of a compiled rule-set file.
func CountAutoList(ctx context.Context, exe, srsPath string) (int, error) {
	tmp, err := os.CreateTemp("", "strelka-list-*.json")
	if err != nil {
		return 0, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if out, err := run(ctx, 20*time.Second, exe, filepath.Dir(srsPath), "rule-set", "decompile", srsPath, "-o", tmp.Name(), "--disable-color"); err != nil {
		return 0, fmt.Errorf("sing-box rule-set decompile: %w: %s", err, lastLine(out))
	}
	raw, err := os.ReadFile(tmp.Name())
	if err != nil {
		return 0, err
	}
	var set struct {
		Rules []map[string]json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		return 0, err
	}
	n := 0
	for _, rule := range set.Rules {
		for _, v := range rule {
			var list []json.RawMessage
			if json.Unmarshal(v, &list) == nil {
				n += len(list)
			} else {
				n++
			}
		}
	}
	return n, nil
}

func run(ctx context.Context, limit time.Duration, exe, dir string, args ...string) ([]byte, error) {
	return runx.Output(ctx, limit, exe, dir, args...)
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// BuildProbe assembles the config of an engine that only tests servers: the
// servers, the selector over them and "direct", the Clash API to ask, and
// with a gate the speed tests' proxy, and nothing else. No TUN and no other
// inbound, so it takes no traffic of anyone's; no cache file and no rule
// sets, so it shares no file with the VPN's engine. It answers tests while
// the VPN is off, and the user may switch the VPN on meanwhile without the
// two getting in each other's way.
func BuildProbe(servers []Server, controller, secret string, g *Gate) ([]byte, error) {
	if len(servers) == 0 {
		return nil, ErrNoServers
	}
	tags := make([]any, 0, len(servers))
	outbounds := []any{nil} // the selector goes first, filled in below
	var endpoints []any
	for _, s := range servers {
		tags = append(tags, s.ID)
		if s.XrayPort > 0 {
			outbounds = append(outbounds, xray.SocksTo(s.ID, s.XrayPort))
			continue
		}
		if len(s.Outbound) == 0 {
			return nil, fmt.Errorf("server %s has no outbound", s.ID)
		}
		if isEndpoint(s.Outbound) {
			endpoints = append(endpoints, s.Outbound)
			continue
		}
		outbounds = append(outbounds, s.Outbound)
	}
	outbounds[0] = map[string]any{"type": "selector", "tag": SelectorTag, "outbounds": tags, "default": servers[0].ID}
	outbounds = append(outbounds, map[string]any{"type": "direct", "tag": DirectTag})
	route := map[string]any{
		"final":                   DirectTag,
		"auto_detect_interface":   true,
		"default_domain_resolver": "dns-direct",
	}
	cfg := map[string]any{
		"log": map[string]any{"level": "warn", "timestamp": true},
		// The servers' own names are looked up by the system, as the VPN's
		// engine does it for them (servers-dns goes to dns-direct there).
		"dns": map[string]any{
			"servers":  []any{map[string]any{"type": "local", "tag": "dns-direct"}},
			"final":    "dns-direct",
			"strategy": "ipv4_only",
		},
		"outbounds": outbounds,
		"route":     route,
		"experimental": map[string]any{
			"clash_api": map[string]any{"external_controller": controller, "secret": secret, "default_mode": ClashRule},
		},
	}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}
	if g != nil {
		ib, rules := gate(g, servers)
		cfg["inbounds"] = []any{ib}
		route["rules"] = rules
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
