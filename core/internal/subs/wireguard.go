package subs

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"strelka/proto"
)

// parseWireGuard reads wireguard:// and wg:// share links into a sing-box 1.14
// WireGuard endpoint map (top-level "endpoints" entry).
//
// Format:
//
//	wireguard://<privateKey>@host:port?publickey=...&address=...&reserved=...&mtu=...&presharedkey=...#name
func parseWireGuard(link string) (parsedServer, error) {
	link = cleanLinkInput(link)
	_, rest, ok := strings.Cut(link, "://")
	if !ok || rest == "" {
		return parsedServer{}, errors.New("битая ссылка")
	}
	beforeFrag, rawFrag, _ := strings.Cut(rest, "#")
	name, err := url.PathUnescape(rawFrag)
	if err != nil {
		name = rawFrag
	}
	beforeQuery, rawQuery, _ := strings.Cut(beforeFrag, "?")
	beforeQuery = strings.TrimSuffix(strings.TrimSpace(beforeQuery), "/")

	privRaw, hostport, ok := cutLast(beforeQuery, "@")
	if !ok || privRaw == "" || hostport == "" {
		return parsedServer{}, errors.New("битая ссылка")
	}
	if un, uerr := url.PathUnescape(privRaw); uerr == nil {
		privRaw = un
	}
	privKey, err := validateWGKey(privRaw)
	if err != nil {
		return parsedServer{}, err
	}

	u, err := url.Parse("wg://" + hostport)
	if err != nil || u.Hostname() == "" {
		return parsedServer{}, errors.New("битая ссылка")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return parsedServer{}, errors.New("ссылка без порта")
	}
	if err := validateHostPort(u.Hostname(), port); err != nil {
		return parsedServer{}, err
	}

	q, _ := url.ParseQuery(rawQuery)
	pubRaw := queryGetCI(q, "publickey", "public_key", "public-key", "pub")
	if pubRaw == "" {
		return parsedServer{}, errors.New("в ссылке WireGuard не указан публичный ключ (publickey)")
	}
	pubKey, err := validateWGKey(pubRaw)
	if err != nil {
		return parsedServer{}, err
	}

	addrRaw := queryGetCI(q, "address", "ip", "local_address")
	addrs, err := parseWGCIDRs(addrRaw)
	if err != nil {
		return parsedServer{}, err
	}

	var psk string
	if pskRaw := queryGetCI(q, "presharedkey", "pre_shared_key", "pre-shared-key", "psk"); pskRaw != "" {
		psk, err = validateWGKey(pskRaw)
		if err != nil {
			return parsedServer{}, err
		}
	}

	reserved, err := parseWGReserved(queryGetCI(q, "reserved"))
	if err != nil {
		return parsedServer{}, err
	}

	mtu := 0
	if mtuRaw := queryGetCI(q, "mtu"); mtuRaw != "" {
		if n, merr := strconv.Atoi(mtuRaw); merr == nil && n >= 576 && n <= 9000 {
			mtu = n
		}
	}

	ep := buildWGEndpoint(u.Hostname(), port, privKey, pubKey, psk, addrs, reserved, mtu)
	return parsedServer{
		name:     name,
		protocol: "wireguard",
		host:     u.Hostname(),
		port:     port,
		via:      proto.ViaSingBox,
		rawOut:   ep,
	}, nil
}

// buildWGEndpoint constructs a sing-box 1.14 WireGuard endpoint map without tag.
func buildWGEndpoint(host string, port int, privKey, pubKey, psk string, addrs []string, reserved []int, mtu int) map[string]any {
	peer := map[string]any{
		"address":     host,
		"port":        port,
		"public_key":  pubKey,
		"allowed_ips": []string{"0.0.0.0/0", "::/0"},
	}
	if psk != "" {
		peer["pre_shared_key"] = psk
	}
	if len(reserved) == 3 {
		peer["reserved"] = reserved
	}
	ep := map[string]any{
		"type":        "wireguard",
		"address":     addrs,
		"private_key": privKey,
		"peers":       []any{peer},
	}
	if mtu > 0 {
		ep["mtu"] = mtu
	}
	return ep
}

// queryGetCI returns the first non-empty value matching any of the candidate
// parameter names case-insensitively.
func queryGetCI(q url.Values, names ...string) string {
	for _, want := range names {
		if v := strings.TrimSpace(q.Get(want)); v != "" {
			return v
		}
		for k, vals := range q {
			if strings.EqualFold(k, want) && len(vals) > 0 {
				if v := strings.TrimSpace(vals[0]); v != "" {
					return v
				}
			}
		}
	}
	return ""
}
