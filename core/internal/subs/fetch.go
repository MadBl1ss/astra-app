package subs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// FetchTimeout bounds one subscription download.
const FetchTimeout = 25 * time.Second

// upgradeProbeTimeout bounds each opportunistic probe for an enriched Xray JSON
// config after the primary agent already returned usable share links.
const upgradeProbeTimeout = 5 * time.Second

// Fetched is what one subscription download brought.
type Fetched struct {
	// Links holds share links returned by the panel. When RawBody is also set
	// (an enriched Xray JSON upgraded over plain links), Links stays populated
	// as the non-Xray fallback for machines without xray.exe.
	Links []string
	// RawBody carries a structured subscription config (Xray JSON, sing-box
	// JSON, or Clash/Mihomo YAML) when the panel served a config instead of a
	// plain share-link list, or served an enriched Xray JSON (with fragment /
	// finalmask) to a fallback User-Agent.
	RawBody string
	// FallbackRawBody carries an alternative non-Xray structured config
	// (sing-box JSON or Clash YAML) received under another User-Agent when
	// RawBody is Xray JSON, so machines without xray.exe can still import.
	FallbackRawBody string
	// Title is the panel's name for the subscription (header profile-title),
	// "" when it sends none.
	Title string
	// Info is the traffic and expiry the panel reports, nil when it does not.
	Info *UserInfo
	// MovedTo is the address the list really came from when the server
	// redirected to an app link (Location: happ://add/https://…); "" when
	// it served the list itself.
	MovedTo string
}

// fetchAgents are tried in order when a panel answers with a whole client
// config (JSON/YAML), 403/404, unsupported-device header, or only stub
// servers. Every try sends the same x-hwid so the panel still counts one
// device.
var fetchAgents = []string{"sing-box", "v2rayN/7.13.8", "Happ/3.13.0"}

const listAgent = "v2rayN/7.13.8"

// UserInfo is the subscription-userinfo header. A nil field means the panel
// did not say, or said "unlimited".
type UserInfo struct {
	Used   *int64
	Total  *int64
	Expire *time.Time
}

// deviceOS is what x-device-os carries.
func deviceOS() string {
	if runtime.GOOS == "windows" {
		return "Windows"
	}
	return "Linux"
}

// Fetch downloads one subscription and returns its share links.
func Fetch(ctx context.Context, hc *http.Client, subURL, hwid string) (Fetched, error) {
	return FetchWithFallback(ctx, hc, subURL, "", hwid)
}

// FetchWithFallback downloads subURL and falls back to fallbackURL (from
// Happ's "#Name?fallback-url=…") when the primary address fails with a
// network error, timeout, or 5xx status.
//
// Remnawave panels with a device limit answer a request without x-hwid with
// a stub server named "App not supported", so every request carries this
// machine's id and OS metadata. The same headers are what Happ or v2RayTun
// would send.
//
// Detours taken as needed: a redirect to an app link is unwrapped and
// followed; an address that turns out to be a web page (or a short link to
// one, which answers apps with 404) is opened as a browser would, and the
// subscription is taken from the page's app buttons; a whole client config,
// 403/404, unsupported-client header, or stub-only list is asked for again
// under fallback User-Agents with the same device headers.
//
// Errors are Russian texts: they end up in the subscription's "error" field.
func FetchWithFallback(ctx context.Context, hc *http.Client, subURL, fallbackURL, hwid string) (Fetched, error) {
	out, err := fetchOne(ctx, hc, subURL, hwid)
	if err == nil || fallbackURL == "" || fallbackURL == subURL || ctx.Err() != nil || !shouldTryFallbackURL(err) {
		return out, err
	}
	fb, fberr := fetchOne(ctx, hc, fallbackURL, hwid)
	if fberr == nil {
		return fb, nil
	}
	return out, err
}

func shouldTryFallbackURL(err error) bool {
	if errors.Is(err, errNoSubOnPage) {
		// An ISP block page on the primary domain looks like an HTML page
		// without subscription buttons; the mirror may still be reachable.
		return true
	}
	var st *statusError
	if errors.As(err, &st) {
		return st.code >= 500 || st.code == http.StatusUnavailableForLegalReasons
	}
	// Network errors and timeouts justify trying the backup mirror; client
	// refusals (encrypted, device limit, bad link) do not.
	var enc *EncryptedError
	if errors.As(err, &enc) {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "не удалось связаться") ||
		strings.Contains(msg, "не ответил вовремя") ||
		strings.Contains(msg, "оборвался")
}

func fetchOne(ctx context.Context, hc *http.Client, subURL, hwid string) (Fetched, error) {
	var out Fetched
	if hc == nil {
		hc = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	hc = stopAtApps(hc)

	addr, agentIdx, pageTried, appFollowed := subURL, 0, false, false
	var encErr error
	var lastReply *reply
	var bestConfig *reply
	var fallbackConfig *reply
	for {
		r, err := get(ctx, hc, addr, fetchAgents[agentIdx], hwid)
		if !pageTried && agentIdx == 0 && mayBePage(r, err) {
			pageTried = true
			found, perr := fromWebPage(ctx, hc, addr)
			if perr == nil && found != subURL && found != addr {
				addr, agentIdx, out.MovedTo = found, 0, found
				encErr, lastReply, bestConfig, fallbackConfig = nil, nil, nil, nil
				continue
			}
			var enc *EncryptedError
			if errors.As(perr, &enc) || (perr != nil && strings.Contains(perr.Error(), "зашифрованной")) {
				encErr = perr
			}
		}

		if err == nil && r.appLink != "" {
			u, uerr := Unwrap(r.appLink)
			if uerr != nil || appFollowed || u.URL == subURL || u.URL == addr {
				return out, appLinkError(uerr)
			}
			appFollowed = true
			addr, agentIdx, out.MovedTo = u.URL, 0, u.URL
			encErr, lastReply, bestConfig, fallbackConfig = nil, nil, nil, nil
			continue
		}

		if err == nil && !r.config && !r.page && !r.encryptedBody {
			if hasUsableLink(r.links) {
				if bestConfig != nil && bestConfig.format == FormatXrayJSON && xrayJSONImprovesLinks(bestConfig.rawBody, r.links) {
					applyUpgradedXray(&out, *bestConfig, r)
					return out, nil
				}
				if agentIdx == 0 {
					if up := probeEnrichedXrayJSON(ctx, hc, addr, hwid, fetchAgents[1:], r); up != nil {
						applyUpgradedXray(&out, *up, r)
						return out, nil
					}
				}
				out.Links, out.Title, out.Info = r.links, r.title, r.info
				return out, nil
			}
			// Keep the first stub/empty reply so metadata and stub errors
			// are preserved if fallback agents also bring nothing usable.
			cp := r
			lastReply = &cp
		}

		if err == nil && r.config && r.rawBody != "" {
			if hasUsableConfig(r.rawBody, true) {
				// Keep a valid structured config (Xray JSON, sing-box JSON, or
				// Clash YAML) while still trying fallback agents for a plain URI
				// list; prefer Xray JSON if multiple config formats appear.
				if bestConfig == nil || (bestConfig.format != FormatXrayJSON && r.format == FormatXrayJSON) {
					cp := r
					bestConfig = &cp
				}
			}
			if r.format != FormatXrayJSON && fallbackConfig == nil && hasUsableConfig(r.rawBody, false) {
				cp := r
				fallbackConfig = &cp
			}
		}

		if r.encryptedBody && encErr == nil {
			encErr = errors.New("провайдер зашифровал содержимое подписки для приложения Happ — попроси у него обычную ссылку подписки (например, для v2rayN)")
		}

		if agentIdx+1 < len(fetchAgents) && shouldRetryAgent(r, err) {
			agentIdx++
			continue
		}

		if bestConfig == nil {
			bestConfig = fallbackConfig
		}
		if bestConfig != nil {
			out.RawBody, out.Title, out.Info = bestConfig.rawBody, bestConfig.title, bestConfig.info
			if fallbackConfig != nil && fallbackConfig.rawBody != bestConfig.rawBody {
				out.FallbackRawBody = fallbackConfig.rawBody
				if out.Title == "" {
					out.Title = fallbackConfig.title
				}
				if out.Info == nil {
					out.Info = fallbackConfig.info
				}
			}
			return out, nil
		}

		var st *statusError
		if err != nil {
			if encErr != nil && errors.As(err, &st) && (st.code == http.StatusNotFound || st.code == http.StatusForbidden) {
				return out, encErr
			}
			if errors.As(err, &st) && out.MovedTo != "" && (st.code == http.StatusNotFound || st.code == http.StatusForbidden) {
				// The page or the redirect worked, so the address is real. Panels
				// that hide the device limit answer a device over it this way.
				return out, fmt.Errorf("%w; так бывает, когда лимит устройств подписки уже занят — удали старое устройство в боте провайдера", err)
			}
			return out, err
		}
		if r.encryptedBody {
			return out, encErr
		}
		if r.config {
			return out, errors.New("сервер подписки прислал готовые настройки другого приложения, а не список серверов")
		}
		if r.page {
			if encErr != nil {
				return out, encErr
			}
			return out, errNoSubOnPage
		}
		if lastReply != nil {
			out.Links, out.Title, out.Info = lastReply.links, lastReply.title, lastReply.info
		} else {
			out.Links, out.Title, out.Info = r.links, r.title, r.info
		}
		return out, nil
	}
}

// probeEnrichedXrayJSON checks whether any Xray-native User-Agent receives an
// Xray JSON config that strictly improves on plain share links returned to
// "sing-box" (e.g. adds TLS ClientHello fragmenting via dialerProxy without
// dropping protocols or exploding balancer groups). Errors and timeouts are
// ignored so an already-working share-link fetch never fails or stalls.
func probeEnrichedXrayJSON(ctx context.Context, hc *http.Client, addr, hwid string, agents []string, base reply) *reply {
	for _, agent := range agents {
		if ctx.Err() != nil {
			return nil
		}
		pctx, cancel := context.WithTimeout(ctx, upgradeProbeTimeout)
		r, err := get(pctx, hc, addr, agent, hwid)
		cancel()
		if err != nil || !r.config || r.format != FormatXrayJSON || r.rawBody == "" {
			continue
		}
		if xrayJSONImprovesLinks(r.rawBody, base.links) {
			cp := r
			return &cp
		}
	}
	return nil
}

func applyUpgradedXray(out *Fetched, xr, links reply) {
	out.RawBody = xr.rawBody
	out.Links = links.links
	out.Title = xr.title
	if out.Title == "" {
		out.Title = links.title
	}
	out.Info = xr.info
	if out.Info == nil {
		out.Info = links.info
	}
}

// shouldRetryAgent reports whether another User-Agent may get a usable list
// from the same panel (response rules, JSON/YAML config, stub server).
func shouldRetryAgent(r reply, err error) bool {
	if r.hwidUnsupported {
		return true
	}
	if err != nil {
		var st *statusError
		return errors.As(err, &st) && (st.code == http.StatusForbidden || st.code == http.StatusNotFound)
	}
	return r.config || r.page || r.encryptedBody || !hasUsableLink(r.links)
}

// hasUsableLink reports whether links contains at least one supported server
// share link that does not look like a provider stub (host 0.0.0.0 or port 0/1).
func hasUsableLink(links []string) bool {
	for _, ln := range links {
		scheme, _, ok := splitScheme(cleanLinkInput(ln))
		if !ok || !serverSchemes[scheme] {
			continue
		}
		if !isStubLink(ln) {
			return true
		}
	}
	return false
}

func isStubLink(ln string) bool {
	ln = cleanLinkInput(ln)
	scheme, rest, _ := strings.Cut(ln, "://")
	scheme = strings.ToLower(scheme)
	if scheme == "vmess" {
		return isVMessStub(ln)
	}
	base, _, _ := strings.Cut(rest, "#")
	base, _, _ = strings.Cut(base, "?")
	_, afterAt, ok := cutLast(base, "@")
	if !ok {
		switch scheme {
		case "ss":
			// Legacy ss://base64(method:pass@host:port) carries host:port inside base64.
			if dec, err := decodeB64(strings.TrimSuffix(base, "/")); err == nil {
				_, afterAt, ok = cutLast(dec, "@")
			}
		case "socks", "socks5":
			// Authless socks5://host:port carries no "@".
			afterAt, ok = base, true
		}
	}
	if !ok {
		return false
	}
	hostport, _, _ := strings.Cut(afterAt, "/")
	if hostport == "0.0.0.0" || strings.HasPrefix(hostport, "0.0.0.0:") ||
		hostport == "[::]" || strings.HasPrefix(hostport, "[::]:") {
		return true
	}
	if idx := strings.LastIndex(hostport, ":"); idx >= 0 && !strings.Contains(hostport[idx:], "]") {
		if p, err := strconv.Atoi(hostport[idx+1:]); err == nil && p < 2 {
			return true
		}
	}
	return false
}

// appLinkError explains a redirect to an app link Fetch could not use.
func appLinkError(err error) error {
	if enc := (*EncryptedError)(nil); errors.As(err, &enc) {
		return fmt.Errorf("провайдер отдаёт её только зашифрованной для приложения %s — попроси у него обычную ссылку подписки", enc.App)
	}
	return errors.New("сервер подписки отправил в приложение, а не отдал подписку")
}

// mayBePage tells an answer that may come from a web page in front of the
// subscription: the page itself, a redirect to nowhere, or 403/404 that
// short-link services give everything but a browser.
func mayBePage(r reply, err error) bool {
	var st *statusError
	if errors.As(err, &st) {
		return st.code == http.StatusNotFound || st.code == http.StatusForbidden
	}
	return err == nil && r.page
}

// statusError is an error status of the subscription server.
type statusError struct{ code int }

func (e *statusError) Error() string {
	return fmt.Sprintf("сервер подписки ответил ошибкой %d", e.code)
}

// reply is one answer of the subscription server.
type reply struct {
	links   []string
	rawBody string
	format  BodyFormat
	title   string
	info    *UserInfo
	// appLink is where a redirect pointed when it pointed at an app.
	appLink string
	// config: a whole client config (JSON or Clash YAML) came instead of the list.
	config bool
	// page: an HTML page came, or a redirect without an address.
	page bool
	// encryptedBody: Happ AES-GCM encrypted payload (encrypt-tag header).
	encryptedBody bool
	// hwidUnsupported: panel answered x-hwid-not-supported: true.
	hwidUnsupported bool
}

func get(ctx context.Context, hc *http.Client, addr, agent, hwid string) (reply, error) {
	var r reply
	req, err := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if err != nil {
		return r, errors.New("ссылка подписки записана неверно")
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("x-hwid", hwid)
	req.Header.Set("x-device-os", deviceOS())
	req.Header.Set("x-ver-os", deviceOSVer())
	// The old tray's value, kept on purpose: the panel has this device on
	// record under it, and a renamed device is one risk too many for a slot
	// on a device-limited plan.
	req.Header.Set("x-device-model", "sing-box-tray")
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return r, errors.New("сервер подписки не ответил вовремя")
		}
		return r, errors.New("не удалось связаться с сервером подписки")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 3 {
		// stopAtApps let only a redirect to an app through, or one with no
		// address, which short links give apps they will not serve.
		if r.appLink = resp.Header.Get("Location"); r.appLink == "" {
			r.page = true
		}
		return r, nil
	}
	// Check HWID error headers before StatusCode >= 400: panels frequently
	// pair x-hwid-max-devices-reached with HTTP 403/404/429.
	if isTruthy(resp.Header.Get("x-hwid-max-devices-reached")) {
		return r, errors.New("лимит устройств исчерпан — удали старое устройство в боте провайдера")
	}
	if isTruthy(resp.Header.Get("x-hwid-not-supported")) {
		r.hwidUnsupported = true
		return r, errors.New("провайдер не принял это устройство")
	}
	if resp.StatusCode >= 400 {
		return r, &statusError{resp.StatusCode}
	}
	if strings.TrimSpace(resp.Header.Get("encrypt-tag")) != "" {
		r.encryptedBody = true
		return r, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return r, errors.New("ответ сервера подписки оборвался")
	}

	text := strings.TrimSpace(strings.TrimPrefix(string(body), "\uFEFF"))
	kind, decoded := DetectBodyFormat(text)
	switch kind {
	case FormatHTML:
		r.page = true
	case FormatXrayJSON, FormatSingBoxJSON, FormatClashYAML:
		r.config = true
		r.format = kind
		r.rawBody = decoded
		if kind == FormatClashYAML {
			_, r.title, r.info = splitLinksAndMeta(decoded)
		}
	case FormatLinks:
		r.links, r.title, r.info = splitLinksAndMeta(decoded)
	default:
		st := strings.TrimSpace(stripJSONC(text))
		if strings.HasPrefix(st, "{") || strings.HasPrefix(st, "[") {
			r.config = true
		} else {
			r.links, r.title, r.info = splitLinksAndMeta(text)
		}
	}
	if h := decodeTitle(resp.Header.Get("profile-title")); h != "" {
		r.title = h
	}
	if info := ParseUserInfo(resp.Header.Get("subscription-userinfo")); info != nil {
		r.info = info
	}
	return r, nil
}

// looksLikeClashYAML recognizes a Clash/Mihomo YAML config with a top-level
// "proxies:" key so DetectBodyFormat and Fetch handle it accurately.
func looksLikeClashYAML(text string) bool {
	for _, ln := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		for _, key := range []string{"proxies:", `"proxies":`, `'proxies':`} {
			if rest, ok := strings.CutPrefix(ln, key); ok {
				rest = strings.TrimSpace(rest)
				if rest == "" || strings.HasPrefix(rest, "#") || strings.HasPrefix(rest, "[") {
					return true
				}
			}
		}
	}
	return false
}

// stopAtApps returns a client that stops at a redirect to an app link
// (Location: happ://add/https://…) instead of failing on the scheme, so
// Fetch can unwrap it. Other redirects go as before.
func stopAtApps(hc *http.Client) *http.Client {
	c := *hc
	next := hc.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 { // the default policy
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

// SplitLinks reads the body of a subscription: a list of share links, one
// per line. Most providers base64 the list (standard or URL-safe); some
// serve it as plain text. Comment lines (#profile-title:, #support-url:, …)
// are skipped so directives containing URLs are never mistaken for servers.
func SplitLinks(body string) []string {
	links, _, _ := splitLinksAndMeta(body)
	return links
}

func splitLinksAndMeta(body string) (links []string, title string, info *UserInfo) {
	text := strings.TrimSpace(strings.TrimPrefix(body, "\uFEFF"))
	if !strings.Contains(text, "://") {
		if dec, ok := decodeSubBodyB64(text); ok {
			text = dec
		}
	}
	text = strings.TrimPrefix(text, "\uFEFF")
	for _, ln := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "#") {
			// Happ and INCY panels also send profile metadata as # directives
			// inside the subscription body.
			k, v, ok := strings.Cut(strings.TrimPrefix(ln, "#"), ":")
			if ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "profile-title":
					if title == "" {
						title = decodeTitle(v)
					}
				case "subscription-userinfo":
					if info == nil {
						info = ParseUserInfo(v)
					}
				}
			}
			continue
		}
		if strings.Contains(ln, "://") {
			links = append(links, ln)
		}
	}
	return links, title, info
}

func decodeSubBodyB64(s string) (string, bool) {
	compact := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(s)
	if compact == "" {
		return "", false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(compact); err == nil && utf8.Valid(b) && strings.Contains(string(b), "://") {
			return string(b), true
		}
	}
	return "", false
}

// decodeTitle reads profile-title, which panels send either plain or as
// "base64:<utf-8 text>" because headers cannot carry Cyrillic.
func decodeTitle(h string) string {
	h = strings.TrimSpace(h)
	if len(h) >= 7 && strings.EqualFold(h[:7], "base64:") {
		if dec, err := decodeB64(h[7:]); err == nil {
			h = strings.TrimSpace(dec)
		}
	}
	if r := []rune(h); len(r) > 60 {
		h = string(r[:60])
	}
	return h
}

// ParseUserInfo reads "upload=1; download=2; total=3; expire=1767225600".
// Zero total and zero expire mean "no limit" and come out as nil.
func ParseUserInfo(h string) *UserInfo {
	if strings.TrimSpace(h) == "" {
		return nil
	}
	// 2^63 is exact in float64; any non-negative finite float64 strictly below
	// it converts to int64 without overflowing to math.MinInt64.
	const maxSafeFloatInt64 = float64(1 << 63)
	vals := map[string]int64{}
	for _, part := range strings.Split(h, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			vals[strings.ToLower(strings.TrimSpace(k))] = n
		} else if f, ferr := strconv.ParseFloat(v, 64); ferr == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 && f < maxSafeFloatInt64 {
			vals[strings.ToLower(strings.TrimSpace(k))] = int64(f)
		}
	}
	if len(vals) == 0 {
		return nil
	}
	info := &UserInfo{}
	_, hasUp := vals["upload"]
	_, hasDown := vals["download"]
	if hasUp || hasDown {
		up, down := vals["upload"], vals["download"]
		var used int64
		if up > math.MaxInt64-down {
			used = math.MaxInt64
		} else {
			used = up + down
		}
		info.Used = &used
	}
	if t := vals["total"]; t > 0 {
		info.Total = &t
	}
	if e := vals["expire"]; e > 0 {
		at := time.Unix(e, 0).UTC()
		info.Expire = &at
	}
	return info
}

// ListEntry is one line of the old Strelka's subscription.txt.
type ListEntry struct {
	Name string // tag prefix, "" only for a lone unnamed subscription
	URL  string
}

var validName = regexp.MustCompile(`[^A-Za-z0-9_.]`)

// CleanPrefix reduces a name to what may prefix a server tag.
func CleanPrefix(name string) string { return validName.ReplaceAllString(name, "") }

// ParseList reads the old subscription.txt: one subscription per line,
// optionally preceded by a short name that prefixes its servers' tags.
// Blank lines and # comments are skipped, and so is any line without a
// "://" link: a stray word or a BOM (the three bytes Notepad prepends) glued to the first comment must not pass
// for a subscription.
func ParseList(s string) []ListEntry {
	var subs []ListEntry
	s = strings.TrimPrefix(s, string(rune(0xFEFF))) // the BOM Notepad prepends
	for _, ln := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Fields(ln)
		sub := ListEntry{URL: f[len(f)-1]}
		if !strings.Contains(sub.URL, "://") {
			continue
		}
		if len(f) > 1 {
			sub.Name = CleanPrefix(f[0])
		}
		subs = append(subs, sub)
	}
	// A lone unnamed subscription keeps plain tags, as it always has.
	if len(subs) > 1 {
		seen := map[string]bool{}
		for i := range subs {
			if subs[i].Name == "" || seen[subs[i].Name] {
				subs[i].Name = fmt.Sprintf("sub%d", i+1)
			}
			seen[subs[i].Name] = true
		}
	}
	return subs
}
