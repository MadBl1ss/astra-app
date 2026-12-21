package subs

import (
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"

	"strelka/internal/xray"
	"strelka/proto"
)

// flexInt unmarshals JSON numbers ("443", 443, 443.0) used by V2RayN VMess
// links, where panels disagree on whether port and aid are strings or ints.
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` {
		*f = 0
		return nil
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		n, err := strconv.Atoi(str)
		if err != nil {
			fl, ferr := strconv.ParseFloat(str, 64)
			if ferr != nil || math.IsNaN(fl) || math.IsInf(fl, 0) || fl < math.MinInt32 || fl > math.MaxInt32 {
				return err
			}
			n = int(fl)
		}
		*f = flexInt(n)
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexInt(n)
		return nil
	}
	var fl float64
	if err := json.Unmarshal(b, &fl); err != nil || math.IsNaN(fl) || math.IsInf(fl, 0) || fl < math.MinInt32 || fl > math.MaxInt32 {
		return errors.New("invalid number")
	}
	*f = flexInt(fl)
	return nil
}

// flexBool unmarshals JSON booleans, 0/1 ints, and "true"/"1" strings.
type flexBool bool

func (f *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` {
		*f = false
		return nil
	}
	var bl bool
	if err := json.Unmarshal(b, &bl); err == nil {
		*f = flexBool(bl)
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		*f = flexBool(n != 0)
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		*f = flexBool(isTruthy(str))
		return nil
	}
	return nil
}

type vmessJSON struct {
	PS            string          `json:"ps"`
	Add           string          `json:"add"`
	Port          flexInt         `json:"port"`
	ID            string          `json:"id"`
	Aid           flexInt         `json:"aid"`
	Scy           string          `json:"scy"`
	Security      string          `json:"security"`
	Net           string          `json:"net"`
	Type          string          `json:"type"`
	Host          string          `json:"host"`
	Path          string          `json:"path"`
	TLS           string          `json:"tls"`
	SNI           string          `json:"sni"`
	ALPN          string          `json:"alpn"`
	FP            string          `json:"fp"`
	Mode          string          `json:"mode"`
	Authority     string          `json:"authority"`
	Seed          string          `json:"seed"`
	Extra         json.RawMessage `json:"extra"`
	PBK           string          `json:"pbk"`
	SID           string          `json:"sid"`
	SPX           string          `json:"spx"`
	AllowInsecure flexBool        `json:"allowInsecure"`
	Insecure      flexBool        `json:"insecure"`
	SkipVerify    flexBool        `json:"skip-cert-verify"`
}

type vmessSpec struct {
	name          string
	host          string
	port          int
	uuid          string
	alterID       int
	security      string
	network       string
	headerType    string
	hostHeader    string
	path          string
	serviceName   string
	mode          string
	authority     string
	seed          string
	extra         string
	tls           string
	sni           string
	alpn          string
	fp            string
	allowInsecure bool
	pbk           string
	sid           string
	spx           string
}

func parseVMess(link string, useXray bool) (parsedServer, error) {
	spec, err := decodeVMessSpec(link)
	if err != nil {
		return parsedServer{}, err
	}
	return buildVMessServer(spec, useXray)
}

func decodeVMessSpec(link string) (vmessSpec, error) {
	link = cleanLinkInput(link)
	_, rest, ok := strings.Cut(link, "://")
	if !ok || rest == "" {
		return vmessSpec{}, errors.New("битая ссылка")
	}
	beforeFrag, rawFrag, _ := strings.Cut(rest, "#")
	fragName, err := url.PathUnescape(rawFrag)
	if err != nil {
		fragName = rawFrag
	}
	beforeQuery, rawQuery, _ := strings.Cut(beforeFrag, "?")
	beforeQuery = strings.TrimSuffix(strings.TrimSpace(beforeQuery), "/")

	// URI form: vmess://uuid@host:port?… or vmess://b64(scy:uuid)@host:port?…
	if strings.Contains(beforeQuery, "@") {
		return parseVMessURI(beforeQuery, rawQuery, fragName)
	}

	// Base64 payload: classic V2RayN JSON or Shadowrocket base64(scy:uuid@host:port).
	dec, err := decodeB64(beforeQuery)
	if err != nil {
		if un, uerr := url.PathUnescape(beforeQuery); uerr == nil {
			dec, err = decodeB64(un)
		}
	}
	if err != nil {
		return vmessSpec{}, errors.New("битая ссылка")
	}
	dec = strings.TrimSpace(dec)
	if strings.HasPrefix(dec, "{") {
		var vj vmessJSON
		if err := json.Unmarshal([]byte(dec), &vj); err != nil {
			return vmessSpec{}, errors.New("битая ссылка")
		}
		return vmessFromJSON(vj, fragName), nil
	}
	if strings.Contains(dec, "@") {
		innerAuth, innerFrag, hasInnerFrag := strings.Cut(dec, "#")
		innerAuth, innerQuery, hasInnerQuery := strings.Cut(innerAuth, "?")
		if fragName == "" && hasInnerFrag {
			if un, uerr := url.PathUnescape(innerFrag); uerr == nil {
				fragName = un
			} else {
				fragName = innerFrag
			}
		}
		if rawQuery == "" && hasInnerQuery {
			rawQuery = innerQuery
		} else if rawQuery != "" && hasInnerQuery {
			rawQuery = innerQuery + "&" + rawQuery
		}
		return parseVMessURI(innerAuth, rawQuery, fragName)
	}
	return vmessSpec{}, errors.New("битая ссылка")
}

func vmessFromJSON(v vmessJSON, fallbackName string) vmessSpec {
	name := strings.TrimSpace(v.PS)
	if name == "" {
		name = strings.TrimSpace(fallbackName)
	}
	tlsMode := strings.ToLower(strings.TrimSpace(v.TLS))
	switch tlsMode {
	case "1", "true":
		tlsMode = "tls"
	case "0", "false", "none":
		tlsMode = ""
	}
	sni := strings.TrimSpace(v.SNI)
	hostHdr := strings.TrimSpace(v.Host)
	if tlsMode == "tls" && sni == "" && hostHdr != "" && !strings.Contains(hostHdr, ",") {
		sni = hostHdr
	}
	netType := strings.ToLower(strings.TrimSpace(v.Net))
	path := strings.TrimSpace(v.Path)
	serviceName := ""
	seed := strings.TrimSpace(v.Seed)
	mode := strings.TrimSpace(v.Mode)
	authority := strings.TrimSpace(v.Authority)
	if netType == "grpc" {
		serviceName = path
		// In V2RayN VMess JSON, "type" carries the gRPC mode ("gun" / "multi")
		// and "host" carries gRPC authority when "authority" is omitted.
		if mode == "" {
			if t := strings.ToLower(strings.TrimSpace(v.Type)); t == "gun" || t == "multi" {
				mode = t
			}
		}
		if authority == "" && hostHdr != "" && !strings.Contains(hostHdr, ",") {
			authority = hostHdr
		}
	} else if netType == "kcp" && seed == "" {
		seed = path
	}
	extraStr := ""
	if len(v.Extra) > 0 && string(v.Extra) != "null" {
		var s string
		if json.Unmarshal(v.Extra, &s) == nil {
			extraStr = strings.TrimSpace(s)
		} else {
			extraStr = strings.TrimSpace(string(v.Extra))
		}
	}
	return vmessSpec{
		name:          name,
		host:          strings.TrimSpace(v.Add),
		port:          int(v.Port),
		uuid:          strings.TrimSpace(v.ID),
		alterID:       int(v.Aid),
		security:      orDefault(strings.TrimSpace(v.Scy), strings.TrimSpace(v.Security)),
		network:       netType,
		headerType:    strings.TrimSpace(v.Type),
		hostHeader:    hostHdr,
		path:          path,
		serviceName:   serviceName,
		mode:          mode,
		authority:     authority,
		seed:          seed,
		extra:         extraStr,
		tls:           tlsMode,
		sni:           sni,
		alpn:          strings.TrimSpace(v.ALPN),
		fp:            strings.TrimSpace(v.FP),
		allowInsecure: bool(v.AllowInsecure || v.Insecure || v.SkipVerify),
		pbk:           strings.TrimSpace(v.PBK),
		sid:           strings.TrimSpace(v.SID),
		spx:           strings.TrimSpace(v.SPX),
	}
}

func parseVMessURI(authority, rawQuery, fragName string) (vmessSpec, error) {
	userinfo, hostport, ok := cutLast(authority, "@")
	if !ok {
		return vmessSpec{}, errors.New("битая ссылка")
	}
	if un, err := url.PathUnescape(userinfo); err == nil {
		userinfo = un
	}
	// Shadowrocket/AEAD URI may carry "auto:uuid" or base64("auto:uuid").
	scy, uuid := "", userinfo
	if !strings.Contains(userinfo, ":") {
		if dec, err := decodeB64(userinfo); err == nil && strings.Contains(dec, ":") {
			userinfo = dec
		}
	}
	if a, b, ok := strings.Cut(userinfo, ":"); ok {
		scy, uuid = strings.TrimSpace(a), strings.TrimSpace(b)
	}
	u, err := url.Parse("vmess://" + hostport)
	if err != nil || u.Hostname() == "" {
		return vmessSpec{}, errors.New("битая ссылка")
	}
	var port int
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		if err != nil {
			return vmessSpec{}, errors.New("ссылка без порта")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return vmessSpec{}, errors.New("ссылка без порта")
	} else {
		port = 443
	}
	q, _ := url.ParseQuery(rawQuery)
	if scy == "" {
		scy = orDefault(q.Get("encryption"), orDefault(q.Get("scy"), q.Get("cipher")))
	}
	aid, _ := strconv.Atoi(orDefault(q.Get("alterId"), q.Get("aid")))
	secParam := strings.ToLower(strings.TrimSpace(q.Get("security")))
	tlsParam := strings.ToLower(strings.TrimSpace(q.Get("tls")))
	var tlsMode string
	switch secParam {
	case "auto", "aes-128-gcm", "chacha20-poly1305", "zero", "aes-128-cfb":
		// Some VMess URI generators put the VMess cipher in "security" and TLS in "tls".
		if scy == "" {
			scy = secParam
		}
		tlsMode = tlsParam
	default:
		tlsMode = orDefault(secParam, tlsParam)
	}
	switch tlsMode {
	case "1", "true":
		tlsMode = "tls"
	case "0", "false", "none":
		tlsMode = ""
	}
	netType := strings.ToLower(strings.TrimSpace(orDefault(q.Get("type"), q.Get("net"))))
	headerType := strings.TrimSpace(q.Get("headerType"))
	if netType == "" {
		switch strings.ToLower(strings.TrimSpace(q.Get("obfs"))) {
		case "websocket", "ws":
			netType = "ws"
		case "http":
			netType = "tcp"
			if headerType == "" {
				headerType = "http"
			}
		case "grpc":
			netType = "grpc"
		case "h2", "http2":
			netType = "h2"
		case "httpupgrade":
			netType = "httpupgrade"
		}
	}
	name := strings.TrimSpace(orDefault(fragName, q.Get("remarks")))
	hostHdr := strings.TrimSpace(orDefault(q.Get("host"), q.Get("obfsParam")))
	sni := strings.TrimSpace(orDefault(q.Get("sni"), q.Get("peer")))
	if tlsMode == "tls" && sni == "" && hostHdr != "" && !strings.Contains(hostHdr, ",") {
		sni = hostHdr
	}
	return vmessSpec{
		name:        name,
		host:        u.Hostname(),
		port:        port,
		uuid:        strings.TrimSpace(uuid),
		alterID:     aid,
		security:    scy,
		network:     netType,
		headerType:  headerType,
		hostHeader:  hostHdr,
		path:        strings.TrimSpace(q.Get("path")),
		serviceName: strings.TrimSpace(orDefault(q.Get("serviceName"), q.Get("path"))),
		mode:        strings.TrimSpace(q.Get("mode")),
		authority:   strings.TrimSpace(q.Get("authority")),
		seed:        strings.TrimSpace(q.Get("seed")),
		extra:       strings.TrimSpace(q.Get("extra")),
		tls:         tlsMode,
		sni:         sni,
		alpn:        strings.TrimSpace(q.Get("alpn")),
		fp:          strings.TrimSpace(q.Get("fp")),
		allowInsecure: isTruthy(q.Get("allowInsecure")) || isTruthy(q.Get("insecure")) || isTruthy(q.Get("allow_insecure")) ||
			isTruthy(q.Get("skip-cert-verify")) || isTruthy(q.Get("skip_cert_verify")),
		pbk: strings.TrimSpace(q.Get("pbk")),
		sid: strings.TrimSpace(q.Get("sid")),
		spx: strings.TrimSpace(q.Get("spx")),
	}, nil
}

func buildVMessServer(spec vmessSpec, useXray bool) (parsedServer, error) {
	if spec.alterID < 0 {
		spec.alterID = 0
	}
	if useXray && (xray.NeedsVMess(spec.network, spec.headerType, spec.tls) ||
		(strings.EqualFold(spec.network, "grpc") && xray.NeedsGRPC(spec.serviceName, spec.mode, spec.authority, orDefault(spec.sni, spec.host)))) {
		xob, err := xray.VMessOutbound(xray.VMessParams{
			Host:          spec.host,
			Port:          spec.port,
			UUID:          spec.uuid,
			AlterID:       spec.alterID,
			Security:      normalizeVMessSecurity(spec.security),
			Network:       spec.network,
			HeaderType:    spec.headerType,
			Path:          spec.path,
			HostHeader:    spec.hostHeader,
			ServiceName:   spec.serviceName,
			Mode:          spec.mode,
			Authority:     spec.authority,
			Seed:          spec.seed,
			Extra:         spec.extra,
			TLS:           spec.tls,
			SNI:           spec.sni,
			ALPN:          spec.alpn,
			Fingerprint:   spec.fp,
			AllowInsecure: spec.allowInsecure,
			PublicKey:     spec.pbk,
			ShortID:       spec.sid,
			SpiderX:       spec.spx,
		})
		if err != nil {
			return parsedServer{}, err
		}
		if err := validateXrayOutbound(xob, spec.host, spec.port); err != nil {
			return parsedServer{}, err
		}
		return parsedServer{
			name:     spec.name,
			protocol: "vmess",
			host:     spec.host,
			port:     spec.port,
			via:      proto.ViaXray,
			xray:     xob,
		}, nil
	}

	q := url.Values{}
	if spec.network != "" {
		q.Set("type", spec.network)
	}
	if spec.headerType != "" {
		q.Set("headerType", spec.headerType)
	}
	if spec.path != "" {
		q.Set("path", spec.path)
	}
	if spec.hostHeader != "" {
		q.Set("host", spec.hostHeader)
	}
	if spec.serviceName != "" {
		q.Set("serviceName", spec.serviceName)
	}
	if spec.sni != "" {
		q.Set("sni", spec.sni)
	}
	if spec.alpn != "" {
		q.Set("alpn", spec.alpn)
	}
	if spec.fp != "" {
		q.Set("fp", spec.fp)
	}
	if spec.allowInsecure {
		q.Set("allowInsecure", "1")
	}
	if spec.pbk != "" {
		q.Set("pbk", spec.pbk)
	}
	if spec.sid != "" {
		q.Set("sid", spec.sid)
	}
	tr, err := transportFromQuery(q)
	if err != nil {
		return parsedServer{}, err
	}
	ob := &outbound{
		Type:       "vmess",
		Server:     spec.host,
		ServerPort: spec.port,
		UUID:       spec.uuid,
		Security:   normalizeVMessSecurity(spec.security),
		AlterID:    spec.alterID,
		TLS:        tlsFromQuery(q, spec.tls),
		Transport:  tr,
	}
	if err := validateOutbound(ob); err != nil {
		return parsedServer{}, err
	}
	return parsedServer{
		name:     spec.name,
		protocol: "vmess",
		host:     ob.Server,
		port:     ob.ServerPort,
		via:      proto.ViaSingBox,
		ob:       ob,
	}, nil
}

// isVMessStub checks whether a vmess:// share link encodes a provider notice
// stub (0.0.0.0 or port < 2) inside its base64 JSON payload.
func isVMessStub(link string) bool {
	spec, err := decodeVMessSpec(link)
	if err != nil {
		return false
	}
	return spec.host == "" || spec.host == "0.0.0.0" || spec.host == "::" || spec.port < 2
}
