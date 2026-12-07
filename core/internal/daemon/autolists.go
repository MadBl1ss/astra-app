package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"strelka/internal/confgen"
	"strelka/internal/store"
	"strelka/proto"
)

// The daemon refreshes the compiled auto-lists (rules/itdog-*.srs) itself:
// sing-box loads them as local binary rule-sets and watches the files for
// changes, so rewriting a file updates the live engine without a restart and
// keeps the UI's count, timestamp and "where will it go" check in sync.

const (
	// autoListRefresh is how old the last check may get before the daemon
	// checks GitHub again automatically.
	autoListRefresh = 24 * time.Hour
	// autoListRetry is the pause after a failed automatic check.
	autoListRetry = 15 * time.Minute
	// autoListTimeout bounds one download attempt.
	autoListTimeout = 25 * time.Second
	// autoListMaxBytes caps one .srs download so a stray redirect cannot
	// fill RAM or disk.
	autoListMaxBytes = 16 << 20
)

// AutoListFetched is the result of fetching one compiled auto-list.
type AutoListFetched struct {
	Data         []byte
	ETag         string
	LastModified string
	NotModified  bool
}

// AutoListFetcher downloads one auto-list. proxy is the running engine's
// local gate when the VPN is on, used as a fallback if direct access fails.
type AutoListFetcher func(ctx context.Context, src confgen.AutoListSource, etag, lastMod string, proxy *url.URL) (AutoListFetched, error)

// DefaultAutoListFetch downloads an auto-list directly first (no VPN traffic
// spent), falling back through the VPN gate if direct access fails.
func DefaultAutoListFetch(ctx context.Context, src confgen.AutoListSource, etag, lastMod string, proxy *url.URL) (AutoListFetched, error) {
	direct := &http.Client{Timeout: autoListTimeout}
	res, err := fetchAutoListHTTP(ctx, direct, src.URL, etag, lastMod)
	if err == nil || proxy == nil {
		return res, err
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyURL(proxy),
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DisableKeepAlives:     true,
	}
	defer tr.CloseIdleConnections()
	viaVPN := &http.Client{Transport: tr, Timeout: autoListTimeout}
	return fetchAutoListHTTP(ctx, viaVPN, src.URL, etag, lastMod)
}

func fetchAutoListHTTP(ctx context.Context, hc *http.Client, rawURL, etag, lastMod string) (AutoListFetched, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return AutoListFetched{}, err
	}
	req.Header.Set("User-Agent", "Astra/"+Version)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastMod != "" {
		req.Header.Set("If-Modified-Since", lastMod)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return AutoListFetched{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return AutoListFetched{
			ETag:         firstNonEmpty(resp.Header.Get("ETag"), etag),
			LastModified: firstNonEmpty(resp.Header.Get("Last-Modified"), lastMod),
			NotModified:  true,
		}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return AutoListFetched{}, fmt.Errorf("сервер ответил %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, autoListMaxBytes+1))
	if err != nil {
		return AutoListFetched{}, err
	}
	if len(data) > autoListMaxBytes {
		return AutoListFetched{}, errors.New("файл слишком большой")
	}
	if !confgen.ValidSRS(data) {
		return AutoListFetched{}, errors.New("получен повреждённый файл списка")
	}
	return AutoListFetched{
		Data:         data,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// autoListEntry is what autolists.json stores per tag.
type autoListEntry struct {
	CheckedAt    time.Time `json:"checkedAt"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
}

// autoListState belongs to the loop.
type autoListState struct {
	meta     map[string]autoListEntry
	updating bool
	tried    time.Time
	waiters  []chan rpcReply
}

func (d *Daemon) loadAutoMeta() {
	saved, err := store.LoadJSON(d.opts.Paths.AutoListsFile(), map[string]autoListEntry{})
	if err != nil {
		d.opts.Logf("auto-lists metadata unreadable, will refresh: %v", err)
		d.al.meta = map[string]autoListEntry{}
		return
	}
	if saved == nil {
		saved = map[string]autoListEntry{}
	}
	d.al.meta = saved
}

func (d *Daemon) saveAutoMeta() {
	if err := store.SaveJSON(d.opts.Paths.AutoListsFile(), d.al.meta); err != nil {
		d.opts.Logf("saving auto-lists metadata: %v", err)
	}
}

// autoListUpdatedAt returns the fresher of the file's modification time and
// the last confirmed check time (when upstream answered 304 Not Modified).
func (d *Daemon) autoListUpdatedAt(tag string, fi os.FileInfo) time.Time {
	mod := fi.ModTime().UTC().Truncate(time.Second)
	if m, ok := d.al.meta[tag]; ok && !m.CheckedAt.IsZero() {
		checked := m.CheckedAt.UTC().Truncate(time.Second)
		if checked.After(mod) {
			return checked
		}
	}
	return mod
}

// autoUpdateLists refreshes the auto-lists once a day in the background.
func (d *Daemon) autoUpdateLists(now time.Time) {
	if d.opts.AutoListFetch == nil || d.al.updating {
		return
	}
	due := false
	for _, src := range confgen.AutoListSources() {
		m, ok := d.al.meta[src.Tag]
		if !ok || m.CheckedAt.IsZero() || now.Sub(m.CheckedAt) >= autoListRefresh {
			due = true
			break
		}
	}
	if !due {
		return
	}
	if !d.al.tried.IsZero() && now.Sub(d.al.tried) < autoListRetry {
		return
	}
	d.al.tried = now
	d.startAutoListUpdate()
}

// rulesUpdateAuto handles rules.updateAuto: refresh the auto-lists now.
func (d *Daemon) rulesUpdateAuto(c rpcCall) (any, *proto.Error, bool) {
	if d.opts.AutoListFetch == nil {
		return nil, proto.Errorf(proto.CodeUnsupported, "Обновление автосписков отключено в этом режиме службы."), false
	}
	d.al.waiters = append(d.al.waiters, c.reply)
	if !d.al.updating {
		d.startAutoListUpdate()
	}
	return nil, nil, true
}

type autoListOutcome struct {
	tag     string
	entry   autoListEntry
	changed bool
	count   int // >= 0 when freshly counted
	mod     time.Time
	size    int64
	err     error
}

func (d *Daemon) startAutoListUpdate() {
	d.al.updating = true
	srcs := confgen.AutoListSources()
	rulesDir := d.opts.Paths.RulesDir()
	exe := d.opts.Paths.Engine(boxName)
	fetch := d.opts.AutoListFetch

	metaSnap := make(map[string]autoListEntry, len(srcs))
	cachedCounts := make(map[string]int, len(srcs))
	for _, s := range srcs {
		metaSnap[s.Tag] = d.al.meta[s.Tag]
		if ci, ok := d.autoInfo[s.Tag]; ok {
			cachedCounts[s.Tag] = ci.count
		} else {
			cachedCounts[s.Tag] = -1
		}
	}

	var proxy *url.URL
	if d.live.Load() && d.prof.Selected != "" {
		if g := d.gate.Load(); g != nil {
			proxy = &url.URL{
				Scheme: "http",
				Host:   fmt.Sprintf("127.0.0.1:%d", g.Port),
				User:   url.UserPassword(confgen.GateUser(d.prof.Selected), g.Password),
			}
		}
	}

	go func() {
		_, exeErr := os.Stat(exe)
		hasBox := exeErr == nil

		outcomes := make([]autoListOutcome, len(srcs))
		var wg sync.WaitGroup
		for i, src := range srcs {
			wg.Add(1)
			go func(i int, src confgen.AutoListSource) {
				defer wg.Done()
				outcomes[i] = fetchAndApplyAutoList(src, rulesDir, exe, hasBox, metaSnap[src.Tag], cachedCounts[src.Tag], proxy, fetch)
			}(i, src)
		}
		wg.Wait()
		d.post(func() { d.autoListsDone(outcomes, time.Now().UTC().Truncate(time.Second)) })
	}()
}

func fetchAndApplyAutoList(
	src confgen.AutoListSource,
	rulesDir, exe string,
	hasBox bool,
	prev autoListEntry,
	cachedCount int,
	proxy *url.URL,
	fetch AutoListFetcher,
) autoListOutcome {
	out := autoListOutcome{tag: src.Tag, count: -1}
	ctx, cancel := context.WithTimeout(context.Background(), autoListTimeout*2)
	defer cancel()

	path := confgen.AutoListFile(rulesDir, src.Tag)
	// Only send conditional headers when a local copy is actually on disk.
	etag, lastMod := prev.ETag, prev.LastModified
	cur, readErr := os.ReadFile(path)
	if readErr != nil {
		etag, lastMod = "", ""
	}

	got, err := fetch(ctx, src, etag, lastMod, proxy)
	if err != nil {
		out.err = err
		return out
	}

	now := time.Now().UTC().Truncate(time.Second)
	out.entry = autoListEntry{
		CheckedAt:    now,
		ETag:         got.ETag,
		LastModified: got.LastModified,
	}

	if got.NotModified || (readErr == nil && bytes.Equal(cur, got.Data)) {
		if fi, err := os.Stat(path); err == nil {
			out.mod = fi.ModTime().UTC().Truncate(time.Second)
			out.size = fi.Size()
			if cachedCount >= 0 {
				out.count = cachedCount
			} else if hasBox {
				if n, err := confgen.CountAutoList(ctx, exe, path); err == nil {
					out.count = n
				}
			}
		}
		return out
	}

	if !confgen.ValidSRS(got.Data) {
		out.err = errors.New("получен повреждённый файл списка")
		return out
	}

	// Validate the binary with sing-box before touching the live file so a
	// broken upstream release never replaces a working rule-set.
	if hasBox {
		tmp, err := os.CreateTemp(rulesDir, src.Tag+".*.tmp.srs")
		if err != nil {
			out.err = err
			return out
		}
		tmpName := tmp.Name()
		_, werr := tmp.Write(got.Data)
		cerr := tmp.Close()
		if werr != nil || cerr != nil {
			os.Remove(tmpName)
			out.err = firstErr(werr, cerr)
			return out
		}
		n, err := confgen.CountAutoList(ctx, exe, tmpName)
		os.Remove(tmpName)
		if err != nil {
			out.err = fmt.Errorf("движок не прочитал список: %w", err)
			return out
		}
		out.count = n
	}

	// Written in place, not via rename: sing-box watches the file itself.
	if err := os.WriteFile(path, got.Data, 0o600); err != nil {
		out.err = err
		return out
	}
	out.changed = true
	if fi, err := os.Stat(path); err == nil {
		out.mod = fi.ModTime().UTC().Truncate(time.Second)
		out.size = fi.Size()
	}
	return out
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (d *Daemon) autoListsDone(outcomes []autoListOutcome, now time.Time) {
	d.al.updating = false
	waiters := d.al.waiters
	d.al.waiters = nil

	var (
		okCount int
		updated bool
		errs    []string
	)
	for _, o := range outcomes {
		if o.err != nil {
			d.opts.Logf("updating auto-list %s: %v", o.tag, o.err)
			errs = append(errs, fmt.Sprintf("%s: %v", o.tag, o.err))
			continue
		}
		okCount++
		entry := o.entry
		if entry.CheckedAt.IsZero() {
			entry.CheckedAt = now
		}
		d.al.meta[o.tag] = entry
		if o.changed {
			updated = true
		}
		if o.count >= 0 && !o.mod.IsZero() {
			d.autoInfo[o.tag] = autoListInfo{mod: o.mod, size: o.size, count: o.count}
		} else if o.changed {
			delete(d.autoInfo, o.tag)
		}
	}

	if okCount > 0 {
		d.saveAutoMeta()
	}

	if okCount == 0 {
		why := "Проверь интернет и попробуй позже."
		if len(errs) > 0 {
			why = errs[0]
		}
		if len(waiters) > 0 {
			d.log(proto.CatRules, proto.LevelProblem, "Не удалось обновить автосписки: "+why)
			perr := proto.Errorf(proto.CodeFetchFailed, "Не удалось обновить автосписки: %s", why)
			for _, w := range waiters {
				w <- rpcReply{err: perr}
			}
		}
		return
	}

	auto := d.currentAutoLists()
	if updated {
		d.log(proto.CatRules, proto.LevelInfo, "Автосписки обновлены.")
	} else if len(waiters) > 0 {
		d.log(proto.CatRules, proto.LevelInfo, "Автосписки проверены: уже актуальны.")
	}
	res := proto.RulesAutoUpdateResult{Auto: auto, Updated: updated}
	for _, w := range waiters {
		w <- rpcReply{result: res}
	}
}

func (d *Daemon) currentAutoLists() []proto.AutoList {
	out := make([]proto.AutoList, 0, len(confgen.AutoLists()))
	for _, tag := range confgen.AutoLists() {
		path := confgen.AutoListFile(d.opts.Paths.RulesDir(), tag)
		fi, err := os.Stat(path)
		if err != nil {
			continue
		}
		at := d.autoListUpdatedAt(tag, fi)
		al := proto.AutoList{Tag: tag, UpdatedAt: &at}
		if cached, ok := d.autoInfo[tag]; ok && cached.mod.Equal(fi.ModTime().UTC().Truncate(time.Second)) && cached.size == fi.Size() {
			al.Count = cached.count
		}
		out = append(out, al)
	}
	return out
}
