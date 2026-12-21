package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strelka/internal/engine"
	"strelka/internal/engine/enginetest"
	"strelka/internal/ipc"
	"strelka/internal/netmon"
	"strelka/internal/store"
	"strelka/internal/testjson"
	"strelka/proto"
)

func TestMain(m *testing.M) {
	enginetest.Main()
	os.Exit(m.Run())
}

var pipeSeq atomic.Int64

// rig is a daemon over the fake engine, served on its own channel, plus a
// client that is subscribed to state and journal.
type rig struct {
	t      *testing.T
	paths  store.Paths
	name   string
	cancel context.CancelFunc
	exited chan error
	c      *ipc.Client

	d        *Daemon
	checkErr atomic.Pointer[error] // what the stand-in for "sing-box check" answers

	last    proto.State
	journal []proto.JournalEntry
	toasts  []proto.Toast
	speed   []proto.SpeedSample // the "speed" notifications, once subscribed

	// network reports a change of the default route to the daemon, in place
	// of the real monitor: up is a network with both IPv4 and IPv6.
	network func(up bool)
	// routes reports the routes as they are, for the tests about IPv6.
	routes func(netmon.State)
}

// fastPolicy has the shape of the real one with pauses a test can wait out.
var fastPolicy = engine.Policy{
	Delays:      []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 150 * time.Millisecond, 200 * time.Millisecond},
	StableAfter: time.Minute,
	CrashLimit:  5,
	CrashWindow: 2 * time.Minute,
}

// testProfile is a profile with two made-up servers, t-DE selected.
const testProfile = `{
  "hwid": "testhwid0123456789",
  "subs": [],
  "servers": [
    {"id": "t-DE", "name": "Germany", "country": "DE", "protocol": "vless", "via": "sing-box", "host": "de.example.com", "port": 443,
     "outbound": {"type": "vless", "tag": "t-DE", "server": "de.example.com", "server_port": 443, "uuid": "11111111-1111-4111-8111-111111111111"}, "sub": ""},
    {"id": "t-NL", "name": "Netherlands", "country": "NL", "protocol": "trojan", "via": "sing-box", "host": "nl.example.com", "port": 443,
     "outbound": {"type": "trojan", "tag": "t-NL", "server": "nl.example.com", "server_port": 443, "password": "made-up"}, "sub": ""}
  ],
  "selected": "t-DE",
  "mode": "rule",
  "favorites": [],
  "nextSub": 1
}`

// newData makes a data folder with a profile of two servers, so the VPN has
// something to start with.
func newData(t *testing.T) store.Paths {
	t.Helper()
	paths := emptyData(t)
	if err := os.WriteFile(paths.ProfileFile(), []byte(testProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	return paths
}

// emptyData is the data folder of a fresh install: no profile at all.
func emptyData(t *testing.T) store.Paths {
	t.Helper()
	paths := store.Paths{Data: t.TempDir(), Engines: t.TempDir()}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	return paths
}

func startRig(t *testing.T, paths store.Paths, script string) *rig {
	t.Helper()
	return startRigWith(t, paths, script, nil)
}

// startRigWith lets a test adjust the daemon's options before it starts.
func startRigWith(t *testing.T, paths store.Paths, script string, tweak func(*Options)) *rig {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{
		t:      t,
		paths:  paths,
		name:   fmt.Sprintf("strelka-test-daemon-%d-%d", os.Getpid(), pipeSeq.Add(1)),
		exited: make(chan error, 1),
	}
	l, err := ipc.Listen(r.name)
	if err != nil {
		t.Fatal(err)
	}
	xrayDir := filepath.Join(paths.Data, "fake-xray")
	os.MkdirAll(xrayDir, 0o700)
	opts := Options{
		Paths: paths,
		// The machine's real routes are none of a test's business.
		WatchNetwork: func(report func(netmon.State)) func() {
			r.routes = report
			r.network = func(up bool) { report(netmon.State{V4: up, V6: up}) }
			r.network(true)
			return func() {}
		},
		Launch: func(cfgPath string) engine.Launch {
			return engine.Launch{
				Exe:  self,
				Args: []string{"run", "-c", cfgPath},
				Env:  enginetest.Env(script, paths.Data, "", ""),
			}
		},
		// The fake stands in for Xray too: all the daemon asks of the helper
		// is that it listens on its first port.
		LaunchXray: func(_ string, port int) engine.Launch {
			return engine.Launch{
				Exe:  self,
				Args: []string{"run"},
				Env:  enginetest.Env("ok", xrayDir, fmt.Sprintf("127.0.0.1:%d", port), ""),
			}
		},
		CheckConfig: func(_ context.Context, path string) error {
			if e := r.checkErr.Load(); e != nil {
				return *e
			}
			return jsonNamed(path)
		},
		CheckXray: func(_ context.Context, path string) error { return jsonNamed(path) },
		Policy:    fastPolicy,
		StopGrace: time.Second,
		Logf:      t.Logf,
		// The real retire would stop the developer's working old Strelka
		// and switch its logon task off. A test that wants it sets its own.
		RetireLegacy: func(context.Context, []string) (int, string, error) {
			t.Error("legacy.retire reached the real machine")
			return 0, "", errors.New("not in tests")
		},
	}
	if tweak != nil {
		tweak(&opts)
	}
	d, err := New(opts)
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	r.d = d
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() { r.exited <- d.Run(ctx, l) }()
	t.Cleanup(r.shutdown)

	dialCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	r.c, err = ipc.Dial(dialCtx, r.name)
	if err != nil {
		t.Fatalf("не подключился к службе: %v", err)
	}
	r.call(proto.MethodStateSubscribe, proto.TopicsParams{Topics: []string{proto.TopicState, proto.TopicJournal, proto.TopicToast}}, nil)
	// Subscribing to state brings the current document at once.
	r.waitState("первое состояние после подписки", func(proto.State) bool { return true })
	return r
}

// jsonNamed is the one thing the stand-in checks do share with the real
// ones: Xray tells a config's format by its extension, so a scratch file
// called xray.json.new is refused before it is even read.
func jsonNamed(path string) error {
	if !strings.HasSuffix(path, ".json") {
		return fmt.Errorf("failed to get format of %s", path)
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	return nil
}

// shutdown stops the daemon the way Ctrl+C does and waits for it.
func (r *rig) shutdown() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	r.cancel = nil
	select {
	case err := <-r.exited:
		if err != nil {
			r.t.Errorf("служба завершилась с ошибкой: %v", err)
		}
	case <-time.After(20 * time.Second):
		r.t.Error("служба не завершилась")
	}
	if r.c != nil {
		r.c.Close()
	}
}

func (r *rig) call(method string, params, result any) {
	r.t.Helper()
	if err := r.tryCall(method, params, result); err != nil {
		r.t.Fatalf("%s: %v", method, err)
	}
}

func (r *rig) tryCall(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return r.c.Call(ctx, method, params, result)
}

// waitState reads notifications until a State satisfies ok. It returns the
// phases seen on the way, in order, without repeats.
func (r *rig) waitState(what string, ok func(proto.State) bool) []string {
	r.t.Helper()
	var phases []string
	deadline := time.After(20 * time.Second)
	for {
		select {
		case n, open := <-r.c.Notifications():
			if !open {
				r.t.Fatalf("соединение закрылось, пока ждал: %s", what)
			}
			switch n.Method {
			case proto.TopicJournal:
				var e proto.JournalEntry
				if err := json.Unmarshal(n.Params, &e); err != nil {
					r.t.Fatalf("запись журнала не разобрана: %v", err)
				}
				r.journal = append(r.journal, e)
			case proto.TopicSpeed:
				var sample proto.SpeedSample
				if err := json.Unmarshal(n.Params, &sample); err != nil {
					r.t.Fatalf("отсчёт замера не разобран: %v", err)
				}
				r.speed = append(r.speed, sample)
			case proto.TopicToast:
				var toast proto.Toast
				if err := json.Unmarshal(n.Params, &toast); err != nil {
					r.t.Fatalf("уведомление не разобрано: %v", err)
				}
				r.toasts = append(r.toasts, toast)
			case proto.TopicState:
				var st proto.State
				if err := json.Unmarshal(n.Params, &st); err != nil {
					r.t.Fatalf("State не разобран: %v", err)
				}
				if st.Rev < r.last.Rev {
					r.t.Fatalf("rev пошёл назад: %d после %d", st.Rev, r.last.Rev)
				}
				r.last = st
				if len(phases) == 0 || phases[len(phases)-1] != st.VPN.Phase {
					phases = append(phases, st.VPN.Phase)
				}
				if ok(st) {
					return phases
				}
			}
		case <-deadline:
			r.t.Fatalf("не дождался: %s. Последнее состояние: phase=%s busy=%v, фазы по пути: %v",
				what, r.last.VPN.Phase, deref(r.last.Busy), phases)
		}
	}
}

func (r *rig) waitPhase(phase string) []string {
	r.t.Helper()
	return r.waitState("phase = "+phase, func(st proto.State) bool { return st.VPN.Phase == phase })
}

func (r *rig) engine() proto.EngineStatus {
	r.t.Helper()
	var res proto.EngineStatusResult
	r.call(proto.MethodEngineStatus, nil, &res)
	if len(res.Engines) == 0 || res.Engines[0].Name != boxName {
		r.t.Fatalf("engine.status: %+v", res)
	}
	return res.Engines[0]
}

func (r *rig) journalHas(level, part string) bool {
	for _, e := range r.journal {
		if e.Level == level && strings.Contains(e.Text, part) {
			return true
		}
	}
	return false
}

func deref(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); engine.Alive(pid); {
		if time.Now().After(deadline) {
			t.Fatalf("процесс движка %d всё ещё жив", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func killProcess(t *testing.T, pid int) {
	t.Helper()
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("не удалось завершить процесс %d: %v", pid, err)
	}
	p.Release()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestStartCrashRecoverStop(t *testing.T) {
	r := startRig(t, newData(t), "ok")

	var hello proto.HelloResult
	r.call(proto.MethodHello, proto.HelloParams{Client: "ctl", Version: "test", Proto: proto.Version}, &hello)
	if hello.Proto != proto.Version || hello.Version != Version || hello.OS == "" {
		t.Errorf("hello: %+v", hello)
	}
	if r.last.VPN.Phase != proto.PhaseOff || r.last.VPN.Desired != proto.DesiredOff || r.last.Busy != nil {
		t.Fatalf("новая служба: phase=%s desired=%s busy=%s", r.last.VPN.Phase, r.last.VPN.Desired, deref(r.last.Busy))
	}

	// off -> starting -> on
	r.call(proto.MethodVPNStart, nil, nil)
	phases := r.waitPhase(proto.PhaseOn)
	if !contains(phases, proto.PhaseStarting) {
		t.Errorf("по пути к on не было starting: %v", phases)
	}
	st := r.last
	if st.VPN.Desired != proto.DesiredOn || st.VPN.Since == nil || st.Busy != nil || st.VPN.FailReason != nil {
		t.Errorf("после старта: %+v busy=%s", st.VPN, deref(st.Busy))
	}
	first := r.engine()
	if !first.Running || first.PID == 0 || first.Since == nil || !engine.Alive(first.PID) {
		t.Fatalf("engine.status после старта: %+v", first)
	}

	// The engine got a config built from the profile, with this run's API
	// address and secret, logging to stderr.
	raw, _ := os.ReadFile(r.paths.RunConfig())
	api := testjson.Get(raw, "experimental.clash_api.external_controller")
	if !strings.HasPrefix(api, "127.0.0.1:") || len(testjson.Get(raw, "experimental.clash_api.secret")) != 32 {
		t.Errorf("clash_api в конфиге: %s", testjson.Get(raw, "experimental.clash_api"))
	}
	sel := testjson.Find(raw, "outbounds", "tag", "proxy")
	if testjson.Get(sel, "outbounds") != `["t-DE","t-NL"]` || testjson.Get(sel, "default") != "t-DE" {
		t.Errorf("селектор в конфиге: %s", sel)
	}
	if testjson.Get(raw, "log.output") != "" || testjson.Get(testjson.Find(raw, "inbounds", "type", "tun"), "interface_name") != "Strelka" {
		t.Errorf("конфиг: log=%s inbounds=%s", testjson.Get(raw, "log"), testjson.Get(raw, "inbounds"))
	}
	if st.Server.Selected == nil || *st.Server.Selected != "t-DE" || len(st.Servers) != 2 || st.VPN.Mode != proto.ModeRule {
		t.Errorf("серверы в состоянии: выбран %s, всего %d", deref(st.Server.Selected), len(st.Servers))
	}

	// on -> recovering -> on, without anyone asking
	killed := time.Now()
	killProcess(t, first.PID)
	r.waitPhase(proto.PhaseRecovering)
	if r.last.VPN.Desired != proto.DesiredOn || r.last.VPN.Since != nil || r.last.Health.Verdict != proto.VerdictEngineRecovering {
		t.Errorf("во время восстановления: %+v verdict=%s", r.last.VPN, r.last.Health.Verdict)
	}
	r.waitPhase(proto.PhaseOn)
	if took := time.Since(killed); took > 5*time.Second {
		t.Errorf("восстановление заняло %v", took)
	}
	second := r.engine()
	if !second.Running || second.PID == first.PID || second.Restarts != 1 {
		t.Errorf("engine.status после восстановления: %+v (был pid %d)", second, first.PID)
	}
	if !r.journalHas(proto.LevelProblem, "неожиданно остановился") || !r.journalHas(proto.LevelInfo, "VPN снова работает") {
		t.Errorf("в журнале нет падения и восстановления: %+v", r.journal)
	}

	// restart: a new process, and the journal says why
	r.call(proto.MethodVPNRestart, nil, nil)
	r.waitPhase(proto.PhaseStarting)
	r.waitPhase(proto.PhaseOn)
	third := r.engine()
	if third.PID == second.PID || third.Restarts != 0 {
		t.Errorf("после vpn.restart: %+v (был pid %d)", third, second.PID)
	}
	waitGone(t, second.PID)

	// on -> stopping -> off
	// (A healthy engine stops within one broadcast interval, so "stopping"
	// may be merged away here; TestStopWithAHungEngine is where it shows.)
	r.call(proto.MethodVPNStop, nil, nil)
	r.waitPhase(proto.PhaseOff)
	if r.last.VPN.Desired != proto.DesiredOff || r.last.Busy != nil || r.last.VPN.Since != nil {
		t.Errorf("после остановки: %+v busy=%s", r.last.VPN, deref(r.last.Busy))
	}
	waitGone(t, third.PID)
	if es := r.engine(); es.Running || es.PID != 0 || es.Since != nil {
		t.Errorf("engine.status после остановки: %+v", es)
	}

	// The journal on disk has the same story, one JSON object per line.
	f, err := os.Open(r.paths.Journal())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var texts []string
	var lastID int64
	for sc := bufio.NewScanner(f); sc.Scan(); {
		var e proto.JournalEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("строка журнала не разобрана: %v", err)
		}
		if e.ID <= lastID {
			t.Errorf("id журнала не растёт: %d после %d", e.ID, lastID)
		}
		lastID = e.ID
		texts = append(texts, e.Text)
	}
	all := strings.Join(texts, "\n")
	for _, part := range []string{"Служба запущена", "VPN включён", "неожиданно остановился", "Перезапускаю VPN", "VPN выключен"} {
		if !strings.Contains(all, part) {
			t.Errorf("в journal.jsonl нет записи «%s»:\n%s", part, all)
		}
	}
}

func TestDesiredSurvivesDaemonRestart(t *testing.T) {
	paths := newData(t)

	r := startRig(t, paths, "ok")
	r.call(proto.MethodVPNStart, nil, nil)
	r.waitPhase(proto.PhaseOn)
	pid := r.engine().PID
	r.shutdown()
	// Shutting the daemon down stops the engine but is not the user's "off".
	waitGone(t, pid)

	r = startRig(t, paths, "ok")
	if r.last.VPN.Desired != proto.DesiredOn {
		t.Fatalf("после перезапуска службы desired = %s, жду on", r.last.VPN.Desired)
	}
	r.waitPhase(proto.PhaseOn) // nobody called vpn.start
	r.call(proto.MethodVPNStop, nil, nil)
	r.waitPhase(proto.PhaseOff)
	// Journal ids continue across the restart.
	firstID := r.journal[0].ID
	if firstID <= 2 {
		t.Errorf("после перезапуска журнал начал нумерацию заново: id %d", firstID)
	}
	r.shutdown()

	r = startRig(t, paths, "ok")
	time.Sleep(300 * time.Millisecond)
	var st proto.State
	r.call(proto.MethodStateGet, nil, &st)
	if st.VPN.Desired != proto.DesiredOff || st.VPN.Phase != proto.PhaseOff {
		t.Errorf("выключенный VPN включился после перезапуска службы: %+v", st.VPN)
	}
	if es := r.engine(); es.Running {
		t.Errorf("движок запущен при desired = off: %+v", es)
	}
}

func TestCrashLoopEndsInFailedAndCanBeRetried(t *testing.T) {
	// Five crashes, then healthy: the first start fails, the retry works.
	r := startRig(t, newData(t), "crash,crash,crash,crash,crash,ok")
	r.call(proto.MethodVPNStart, nil, nil)
	phases := r.waitPhase(proto.PhaseFailed)
	if contains(phases, proto.PhaseOn) || contains(phases, proto.PhaseRecovering) {
		t.Errorf("движок ни разу не поднялся, а фазы: %v", phases)
	}
	st := r.last
	if st.VPN.FailReason == nil || *st.VPN.FailReason != proto.FailCrashLoop || st.VPN.FailText == nil || *st.VPN.FailText == "" {
		t.Fatalf("причина сбоя: %s / %s", deref(st.VPN.FailReason), deref(st.VPN.FailText))
	}
	if st.VPN.Desired != proto.DesiredOn || st.Busy != nil || st.Health.Verdict != proto.VerdictEngineFailed {
		t.Errorf("в failed: desired=%s busy=%s verdict=%s", st.VPN.Desired, deref(st.Busy), st.Health.Verdict)
	}
	if !r.journalHas(proto.LevelCritical, "VPN не запускается") {
		t.Errorf("в журнале нет критичной записи: %+v", r.journal)
	}
	if n := enginetest.Starts(r.paths.Data); n != 5 {
		t.Errorf("до crashloop движок запускался %d раз, жду 5", n)
	}

	r.call(proto.MethodVPNStart, nil, nil)
	r.waitPhase(proto.PhaseOn)
	if r.last.VPN.FailReason != nil || r.last.VPN.FailText != nil {
		t.Errorf("причина сбоя не снята после успешного старта: %s", deref(r.last.VPN.FailReason))
	}
}

func TestNoServersAndRejectedConfig(t *testing.T) {
	// A fresh install: nothing to start with.
	r := startRig(t, emptyData(t), "ok")
	err := r.tryCall(proto.MethodVPNStart, nil, nil)
	var perr *proto.Error
	if !errors.As(err, &perr) || perr.Code != proto.CodeNoServers {
		t.Fatalf("vpn.start без серверов: %v, жду код %d", err, proto.CodeNoServers)
	}
	if r.last.VPN.Desired != proto.DesiredOff || r.last.VPN.Phase != proto.PhaseOff {
		t.Errorf("после отказа: %+v", r.last.VPN)
	}
	r.shutdown()

	// The engine refuses the config: the VPN fails with the reason "config"
	// and the engine is never started.
	paths := newData(t)
	r = startRig(t, paths, "ok")
	refusal := errors.New("sing-box check: unknown field")
	r.checkErr.Store(&refusal)
	r.call(proto.MethodVPNStart, nil, nil)
	r.waitPhase(proto.PhaseFailed)
	if r.last.VPN.FailReason == nil || *r.last.VPN.FailReason != proto.FailConfig {
		t.Fatalf("движок не принял конфиг: причина %s, жду config", deref(r.last.VPN.FailReason))
	}
	if n := enginetest.Starts(paths.Data); n != 0 {
		t.Errorf("с негодным конфигом движок всё равно запускался: %d", n)
	}
	if _, err := os.Stat(paths.RunConfig()); err == nil {
		t.Error("непроверенный конфиг стал рабочим")
	}

	r.call(proto.MethodVPNStop, nil, nil)
	r.waitPhase(proto.PhaseOff)
	if r.last.VPN.FailReason != nil || r.last.VPN.Desired != proto.DesiredOff {
		t.Errorf("после stop из failed: %+v", r.last.VPN)
	}

	// With the cause gone the next start works.
	r.checkErr.Store(nil)
	r.call(proto.MethodVPNStart, nil, nil)
	r.waitPhase(proto.PhaseOn)
}

func TestErrorsAreCodedAndWorded(t *testing.T) {
	r := startRig(t, newData(t), "ok")
	check := func(method string, params any, code int) {
		t.Helper()
		err := r.tryCall(method, params, nil)
		var perr *proto.Error
		if !errors.As(err, &perr) || perr.Code != code {
			t.Errorf("%s: %v, жду код %d", method, err, code)
			return
		}
		if perr.Message == "" || !strings.ContainsAny(perr.Message, "абвгдеёжзийклмнопрстуфхцчшщъыьэюя") {
			t.Errorf("%s: текст ошибки должен быть русским: %q", method, perr.Message)
		}
	}
	check(proto.MethodModeSet, map[string]string{"mode": "всё"}, proto.CodeInvalidParams)
	check(proto.MethodModeSet, nil, proto.CodeInvalidParams)
	check(proto.MethodServerSelect, proto.IDParams{ID: "нет-такого"}, proto.CodeNotFound)
	check(proto.MethodServerTest, proto.ServerTestParams{IDs: []string{"нет-такого"}}, proto.CodeNotFound)
	check(proto.MethodServerRemove, proto.IDParams{ID: "нет-такого"}, proto.CodeNotFound)
	check(proto.MethodSubsAdd, proto.SubsAddParams{URL: "не ссылка"}, proto.CodeInvalid)
	check(proto.MethodSubsAddLink, proto.SubsAddLinkParams{Link: "vmess://abc"}, proto.CodeInvalid)
	check(proto.MethodSubsUpdate, nil, proto.CodeNotFound) // no subscriptions
	check(proto.MethodSubsRemove, proto.IDParams{ID: "s9"}, proto.CodeNotFound)
	check(proto.MethodRulesAdd, proto.RulesAddParams{List: "vpn", Value: "просто слово"}, proto.CodeInvalid)
	check(proto.MethodRulesAdd, proto.RulesAddParams{List: "мимо", Value: "example.com"}, proto.CodeInvalidParams)
	check(proto.MethodRulesRemove, proto.RuleRef{List: "vpn", Kind: "suffix", Value: "no.example.com"}, proto.CodeNotFound)
	check(proto.MethodSettingsSet, map[string]any{"patch": map[string]any{"нет": 1}}, proto.CodeInvalidParams)
	check(proto.MethodSettingsSet, map[string]any{"patch": map[string]any{"ipv6": "иногда"}}, proto.CodeInvalidParams)
	for _, invalid := range []any{"direct", "", false, nil} {
		check(proto.MethodSettingsSet, map[string]any{"patch": map[string]any{"smartDns": invalid}}, proto.CodeInvalidParams)
	}
	for _, invalid := range []any{"unknown", "", "http://1.1.1.1/dns-query", "https://localhost/dns-query", "https://bad host/dns-query", false, nil} {
		check(proto.MethodSettingsSet, map[string]any{"patch": map[string]any{"dnsServer": invalid}}, proto.CodeInvalidParams)
	}
	check(proto.MethodSettingsSet, map[string]any{"patch": map[string]any{"localProxyPort": 80}}, proto.CodeInvalidParams)
	// A multi-key patch must name the actually invalid field, not an earlier valid one.
	var multiErr *proto.Error
	if err := r.tryCall(proto.MethodSettingsSet, map[string]any{"patch": map[string]any{"dnsServer": proto.DNSCloudflare, "localProxyPort": 80}}, nil); !errors.As(err, &multiErr) || multiErr.Code != proto.CodeInvalidParams || !strings.Contains(multiErr.Message, "localProxyPort") {
		t.Errorf("multi-key invalid patch error = %v, want localProxyPort", err)
	}
	check(proto.MethodLegacyImport, proto.LegacyImportParams{Dir: t.TempDir()}, proto.CodeInvalid) // not an old Strelka
	check("нет.такого", nil, proto.CodeMethodNotFound)
	check(proto.MethodStateSubscribe, map[string]any{"topics": []string{"всё"}}, proto.CodeInvalidParams)
	check(proto.MethodStateSubscribe, map[string]any{"topics": "state"}, proto.CodeInvalidParams)
	check(proto.MethodVPNRestart, nil, proto.CodeInvalid) // VPN is off

	// start, stop and stop again are all fine and idempotent
	r.call(proto.MethodVPNStop, nil, nil)
	r.call(proto.MethodVPNStart, nil, nil)
	r.call(proto.MethodVPNStart, nil, nil)
	r.waitPhase(proto.PhaseOn)
	r.call(proto.MethodVPNStart, nil, nil)
}

// A hung engine must not hang "stop": the user gets off within the grace.
func TestStopWithAHungEngine(t *testing.T) {
	r := startRig(t, newData(t), "hang")
	r.call(proto.MethodVPNStart, nil, nil)
	r.waitPhase(proto.PhaseOn)
	pid := r.engine().PID

	asked := time.Now()
	r.call(proto.MethodVPNStop, nil, nil)
	// While it is stopping, a start is refused rather than queued.
	err := r.tryCall(proto.MethodVPNStart, nil, nil)
	var perr *proto.Error
	if !errors.As(err, &perr) || perr.Code != proto.CodeBusy {
		t.Errorf("vpn.start во время остановки: %v, жду busy", err)
	}
	sawStopping := false
	r.waitState("phase = off", func(st proto.State) bool {
		if st.VPN.Phase == proto.PhaseStopping {
			sawStopping = st.Busy != nil && *st.Busy == proto.BusyStopping && st.VPN.Desired == proto.DesiredOff
		}
		return st.VPN.Phase == proto.PhaseOff
	})
	if !sawStopping {
		t.Error("пока движок останавливался, не было состояния stopping с busy = stopping")
	}
	if took := time.Since(asked); took > 5*time.Second {
		t.Errorf("остановка зависшего движка заняла %v", took)
	}
	waitGone(t, pid)
}

// A burst of changes leaves as a few documents, not one per change, and the
// last one carries the final state.
func TestStateBroadcastIsCoalesced(t *testing.T) {
	r := startRig(t, newData(t), "crash")
	start := time.Now()
	startRev := r.last.Rev
	r.call(proto.MethodVPNStart, nil, nil)
	docs := 0
	r.waitState("failed после серии падений", func(st proto.State) bool {
		docs++
		return st.VPN.Phase == proto.PhaseFailed
	})
	elapsed := time.Since(start)
	changes := int(r.last.Rev - startRev)
	limit := int(elapsed/minStateInterval) + 2
	if docs > limit {
		t.Errorf("за %v пришло %d документов, предел %d (10 в секунду)", elapsed, docs, limit)
	}
	if docs >= changes {
		t.Errorf("изменений %d, документов %d: склейки не было", changes, docs)
	}
	var st proto.State
	r.call(proto.MethodStateGet, nil, &st)
	if st.Rev != r.last.Rev || st.VPN.Phase != proto.PhaseFailed {
		t.Errorf("последний документ (rev %d) не совпадает с текущим состоянием (rev %d)", r.last.Rev, st.Rev)
	}
}

func TestSecondDaemonOnTheSameChannelIsRefused(t *testing.T) {
	r := startRig(t, newData(t), "ok")
	if l, err := ipc.Listen(r.name); err == nil {
		l.Close()
		t.Fatal("второй слушатель на канале службы должен получить ошибку")
	}
}
