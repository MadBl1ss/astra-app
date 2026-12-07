package daemon

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"time"

	"strelka/internal/profile"
	"strelka/internal/subs"
	"strelka/proto"
)

// vetIsolateBudget caps worst-case Phase 2 engine-spawn time when a panel
// returns hundreds of individually broken servers at once.
const vetIsolateBudget = 20 * time.Second

// vetAndFilter vets cand against sing-box and Xray.
//
// Fast path: check the whole candidate profile once (zero overhead when valid).
// Slow path: when either engine rejects the candidate, binary-isolate ONLY the
// newly added/updated servers of that engine, remove the offending ones, and
// record their human-readable Russian reasons in outcome.skipped. Servers of
// other subscriptions are never touched.
//
// Returns a non-nil *proto.Error only when subs.add (0 surviving servers) or
// subs.addLink (rejected server) must fail outright.
func (d *Daemon) vetAndFilter(
	j *subsJob,
	cand *profile.Profile,
	old []profile.Server,
	oldSubs []profile.Sub,
	settings proto.Settings,
	prevPorts map[string]int,
	res *subsResult,
	now time.Time,
) *proto.Error {
	ctx := context.Background()

	checkSingBox := func(servers []profile.Server) error {
		if len(servers) == 0 {
			return nil
		}
		tmp := *cand
		tmp.Servers = servers
		pl, err := d.planFor(&tmp, settings, prevPorts)
		if err != nil {
			return err
		}
		err = d.vetSingBox(ctx, pl, "check")
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	checkSingBoxProbe := func(servers []profile.Server) error {
		if len(servers) == 0 {
			return nil
		}
		tmp := *cand
		tmp.Servers = servers
		pl, err := d.planFor(&tmp, settings, prevPorts)
		if err != nil {
			return err
		}
		err = d.vetSingBoxProbe(ctx, pl, "check")
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	checkXray := func(servers []profile.Server) error {
		var xsrvs []profile.Server
		for _, s := range servers {
			if s.Via == proto.ViaXray {
				xsrvs = append(xsrvs, s)
			}
		}
		if len(xsrvs) == 0 {
			return nil
		}
		tmp := *cand
		tmp.Servers = xsrvs
		pl, err := d.planFor(&tmp, settings, prevPorts)
		if err != nil {
			return err
		}
		err = d.vetXray(ctx, pl, "check")
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	// Phase 1: fast path on the full candidate profile.
	boxErr := checkSingBox(cand.Servers)
	xrayErr := checkXray(cand.Servers)
	if boxErr == nil && xrayErr == nil {
		return nil
	}

	// Identify which servers belong to this job (new link or updated subs).
	updatedSubs := map[string]bool{}
	for _, o := range res.outcomes {
		if o.err == nil && o.id != "" {
			updatedSubs[o.id] = true
		}
	}
	isNew := func(s profile.Server) bool {
		if res.newLink != "" {
			return s.ID == res.newLink
		}
		return updatedSubs[s.Sub]
	}

	bad := map[string]string{}        // server ID -> translated Russian reason
	badBySub := map[string][]string{} // sub ID -> reasons in discovery order
	rejectServer := func(srv profile.Server, err error) {
		reason := translateEngineError(err)
		d.opts.Logf("rejected server %s (%s): %v", srv.ID, srv.Host, err)
		bad[srv.ID] = reason
		badBySub[srv.Sub] = append(badBySub[srv.Sub], reason)
	}

	deadline := time.Now().Add(vetIsolateBudget)
	isolate := func(suspects []profile.Server, check func([]profile.Server) error, rootErr error, useXrayTag bool) {
		var walk func(batch []profile.Server, knownErr error)
		walk = func(batch []profile.Server, knownErr error) {
			if len(batch) == 0 {
				return
			}
			err := knownErr
			if err == nil {
				err = check(batch)
				if err == nil {
					return
				}
			}
			if len(batch) == 1 {
				rejectServer(batch[0], err)
				return
			}
			// Fast path for Xray: its error names the exact failing outbound tag
			// (or one of its "<id>__aux_*" auxiliary outbounds), isolating a
			// single bad server in O(1) checks instead of O(log n).
			if useXrayTag {
				if idx := matchXrayErrorServer(batch, err); idx >= 0 {
					rejectServer(batch[idx], err)
					rest := make([]profile.Server, 0, len(batch)-1)
					rest = append(rest, batch[:idx]...)
					rest = append(rest, batch[idx+1:]...)
					walk(rest, nil)
					return
				}
			}
			if time.Now().After(deadline) {
				// Isolation budget spent on an overwhelmingly broken batch:
				// drop the remaining failing slice with the engine's reason.
				for _, srv := range batch {
					rejectServer(srv, err)
				}
				return
			}
			mid := len(batch) / 2
			walk(batch[:mid], nil)
			walk(batch[mid:], nil)
		}
		walk(suspects, rootErr)
	}

	// Phase 2: binary-isolate newly added/updated servers per failing engine.
	if boxErr != nil {
		var newBox []profile.Server
		for _, s := range cand.Servers {
			if isNew(s) && s.Via == proto.ViaSingBox {
				newBox = append(newBox, s)
			}
		}
		if len(newBox) > 0 {
			// Probe config skips .srs rule-set compilation (~4x faster per step).
			// Fall back to full checkSingBox only if the probe config unexpectedly
			// accepts newBox (e.g. a failure tied to the full template).
			if probeErr := checkSingBoxProbe(newBox); probeErr != nil {
				isolate(newBox, checkSingBoxProbe, probeErr, false)
			} else {
				var rootErr error
				if len(newBox) == len(cand.Servers) {
					rootErr = boxErr
				}
				isolate(newBox, checkSingBox, rootErr, false)
			}
		}
	}
	if xrayErr != nil {
		var newXray []profile.Server
		totalXray := 0
		for _, s := range cand.Servers {
			if s.Via == proto.ViaXray {
				totalXray++
				if isNew(s) {
					newXray = append(newXray, s)
				}
			}
		}
		var rootErr error
		if len(newXray) == totalXray || matchXrayErrorServer(newXray, xrayErr) >= 0 {
			rootErr = xrayErr
		}
		isolate(newXray, checkXray, rootErr, true)
	}

	firstErr := boxErr
	if firstErr == nil {
		firstErr = xrayErr
	}

	// Single server added by link.
	if j.link != "" {
		reason, rejected := bad[res.newLink]
		if !rejected {
			d.opts.Logf("new server rejected: %v", firstErr)
			reason = translateEngineError(firstErr)
		}
		return proto.Errorf(proto.CodeInvalid, "Сервер не добавлен: %s.", reason)
	}

	// Drop only the guilty servers from cand.
	if len(bad) > 0 {
		cand.Servers = slices.DeleteFunc(cand.Servers, func(s profile.Server) bool {
			_, drop := bad[s.ID]
			return drop
		})
	}

	// Fold per-server engine rejections into each subscription's outcome.
	for i := range res.outcomes {
		o := &res.outcomes[i]
		if o.err != nil {
			continue
		}
		reasons := badBySub[o.id]
		if len(reasons) == 0 {
			continue
		}
		o.skipped = mergeSkipped(o.skipped, reasons)
		o.servers = cand.CountOf(o.id)
		if o.servers == 0 {
			reason := reasons[0]
			if j.add != nil {
				return proto.Errorf(proto.CodeInvalid, "Подписка не добавлена: %s.", reason)
			}
			// Restore only this subscription's previous servers and metadata.
			restoreSub(cand, old, oldSubs, o.id)
			o.err = errors.New(reason)
			cand.FetchFailed(o.id, o.err, now)
		}
	}

	// Final invariant check: never adopt a candidate that either engine rejects.
	if len(cand.Servers) > 0 {
		finalErr := checkSingBox(cand.Servers)
		if finalErr == nil {
			finalErr = checkXray(cand.Servers)
		}
		if finalErr != nil {
			d.opts.Logf("filtered candidate still rejected: %v", finalErr)
			reason := translateEngineError(finalErr)
			if j.add != nil {
				return proto.Errorf(proto.CodeInvalid, "Подписка не добавлена: %s.", reason)
			}
			cand.Servers = old
			for i := range res.outcomes {
				if res.outcomes[i].err == nil {
					restoreSubMeta(cand, oldSubs, res.outcomes[i].id)
					res.outcomes[i].err = errors.New(reason)
					cand.FetchFailed(res.outcomes[i].id, res.outcomes[i].err, now)
				}
			}
		}
	}

	return nil
}

// restoreSub puts a single subscription's previous servers and metadata from
// before the failed refresh back into cand without disturbing other subs.
func restoreSub(cand *profile.Profile, old []profile.Server, oldSubs []profile.Sub, subID string) {
	restoreSubMeta(cand, oldSubs, subID)
	var prev []profile.Server
	for _, s := range old {
		if s.Sub == subID {
			prev = append(prev, s)
		}
	}
	if len(prev) == 0 {
		return
	}
	before := map[string]bool{}
	for _, s := range cand.Subs {
		if s.ID == subID {
			break
		}
		before[s.ID] = true
	}
	at := 0
	for i, s := range cand.Servers {
		if before[s.Sub] {
			at = i + 1
		}
	}
	cand.Servers = slices.Insert(cand.Servers, at, prev...)
}

func restoreSubMeta(cand *profile.Profile, oldSubs []profile.Sub, subID string) {
	cur := cand.Sub(subID)
	if cur == nil {
		return
	}
	for _, prev := range oldSubs {
		if prev.ID == subID {
			cur.Name = prev.Name
			cur.AutoName = prev.AutoName
			cur.UpdatedAt = prev.UpdatedAt
			cur.ExpireAt = prev.ExpireAt
			cur.UsedBytes = prev.UsedBytes
			cur.TotalBytes = prev.TotalBytes
			return
		}
	}
}

func mergeSkipped(existing []subs.Skipped, extraReasons []string) []subs.Skipped {
	counts := map[string]int{}
	for _, s := range existing {
		counts[s.Reason] += s.Count
	}
	for _, r := range extraReasons {
		counts[r]++
	}
	out := make([]subs.Skipped, 0, len(counts))
	for r, n := range counts {
		out = append(out, subs.Skipped{Reason: r, Count: n})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Reason < out[b].Reason })
	return out
}

// matchXrayErrorServer extracts the failing outbound tag from an Xray config
// error ("failed to build outbound config with tag <TAG> > ...") and returns
// the matching server's index in batch, or -1 when not identifiable.
func matchXrayErrorServer(batch []profile.Server, err error) int {
	if err == nil {
		return -1
	}
	const marker = "failed to build outbound config with tag "
	msg := err.Error()
	idx := strings.Index(msg, marker)
	if idx < 0 {
		return -1
	}
	rest := msg[idx+len(marker):]
	tag, _, _ := strings.Cut(rest, " >")
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return -1
	}
	for i, srv := range batch {
		if srv.ID == tag {
			return i
		}
	}
	for i, srv := range batch {
		if strings.HasPrefix(tag, srv.ID+"__aux_") {
			return i
		}
	}
	return -1
}

// translateEngineError turns raw sing-box / Xray validation errors into clear
// Russian explanations without exposing temp paths or internal stack chains.
func translateEngineError(err error) string {
	if err == nil {
		return "движок не принял настройки сервера"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "unknown method") || strings.Contains(msg, "unknown cipher method"):
		return "устаревший или неподдерживаемый метод шифрования Shadowsocks"
	case strings.Contains(msg, "shadowsocks_2022") || strings.Contains(msg, "shadowsocks 2022"):
		return "некорректный ключ Shadowsocks 2022"
	case strings.Contains(msg, "reserved") && (strings.Contains(msg, "3 bytes") || strings.Contains(msg, "wireguard") || strings.Contains(msg, "peer")):
		return "некорректное поле reserved для WireGuard"
	case strings.Contains(msg, "wireguard") && (strings.Contains(msg, "secret key") || strings.Contains(msg, "publickey") || strings.Contains(msg, "public_key") || strings.Contains(msg, "deserialize key") || strings.Contains(msg, "key must not be empty")),
		strings.Contains(msg, "failed to deserialize key"):
		return "некорректный ключ WireGuard"
	case strings.Contains(msg, "public_key") || strings.Contains(msg, "publickey") ||
		(strings.Contains(msg, "reality") && strings.Contains(msg, "password")):
		return "некорректный публичный ключ REALITY"
	case strings.Contains(msg, "short_id") || strings.Contains(msg, "shortid"):
		return "некорректный shortId для REALITY"
	case strings.Contains(msg, "utls is required"):
		return "для REALITY требуется включённый uTLS"
	case strings.Contains(msg, "utls fingerprint") || strings.Contains(msg, `unknown "fingerprint"`):
		return "неподдерживаемый отпечаток TLS (fingerprint)"
	case strings.Contains(msg, "unsupported flow") || strings.Contains(msg, "unknown flow") ||
		(strings.Contains(msg, `"flow"`) && strings.Contains(msg, "doesn't support")):
		return "неподдерживаемый параметр flow"
	case strings.Contains(msg, `unsupported "encryption"`):
		return "неподдерживаемый параметр шифрования VLESS"
	case strings.Contains(msg, "xhttp") && strings.Contains(msg, "unsupported mode"):
		return "неподдерживаемый режим XHTTP"
	case strings.Contains(msg, "missing obfs password"):
		return "не указан пароль обфускации Hysteria2"
	case strings.Contains(msg, "missing password") || strings.Contains(msg, "password is not specified"):
		return "не указан пароль сервера"
	case strings.Contains(msg, "congestion control"):
		return "неподдерживаемый алгоритм управления перегрузкой TUIC"
	case strings.Contains(msg, "invalid uuid"):
		return "некорректный идентификатор (UUID)"
	case strings.Contains(msg, "vless without tls or other encryption is prohibited"):
		return "сервер VLESS без шифрования (TLS/REALITY) не принимается Xray"
	case strings.Contains(msg, "the feature http transport") && strings.Contains(msg, "has been removed"):
		return "устаревший транспорт HTTP/2 больше не поддерживается Xray"
	case strings.Contains(msg, "allowinsecure"):
		return "параметр allowInsecure больше не поддерживается Xray"
	case strings.Contains(msg, "decode key") || strings.Contains(msg, "decode private key") ||
		strings.Contains(msg, "decode public key") || strings.Contains(msg, "decode pre shared key"):
		return "некорректный ключ шифрования"
	case strings.Contains(msg, "missing allowed ips"):
		return "в настройках WireGuard не указаны разрешённые адреса"
	case strings.Contains(msg, "parseprefix") || strings.Contains(msg, "invalid address"):
		return "некорректный IP-адрес в настройках сервера"
	case strings.Contains(msg, "dialerproxy") || strings.Contains(msg, "detour") || strings.Contains(msg, "outbound not found"):
		return "не найдена связанная точка маршрутизации сервера"
	case strings.Contains(msg, "unknown transport") || strings.Contains(msg, "unknown network"):
		return "неподдерживаемый тип транспорта"
	case strings.Contains(msg, "bad port range"):
		return "некорректный диапазон портов сервера"
	case strings.Contains(msg, "unknown field"):
		return "движок не поддерживает один из параметров сервера"
	case strings.Contains(msg, "server_port") || strings.Contains(msg, ".port") ||
		strings.Contains(msg, "invalid port") || strings.Contains(msg, "missing port") ||
		strings.Contains(msg, "bad port") || strings.Contains(msg, "port out of range"):
		return "некорректный порт сервера"
	default:
		return "движок не принял настройки сервера"
	}
}
