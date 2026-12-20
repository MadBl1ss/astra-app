package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"strelka/internal/clash"
	"strelka/internal/confgen"
	"strelka/internal/engine"
	"strelka/internal/profile"
	"strelka/internal/rules"
	"strelka/internal/store"
	"strelka/internal/xray"
	"strelka/proto"
)

// plan is everything the next engine start is built from: a frozen copy of
// what the profile and the settings say. The loop makes a new one whenever
// they change; the supervisors' goroutines only ever read the latest.
type plan struct {
	gen   uint64
	in    confgen.Input // without the Clash API address, which is per start
	xray  []xray.Server
	ports map[string]int // server id -> local port of its Xray inbound
}

// planFor builds a plan from a profile. It touches no loop state, so a
// background job can call it for a profile that is still a candidate. prev
// are the ports of the plan in use: a server keeps its port.
func (d *Daemon) planFor(p *profile.Profile, s proto.Settings, prev map[string]int) (*plan, error) {
	var tags []string
	for _, srv := range p.Servers {
		if srv.Via == proto.ViaXray {
			tags = append(tags, srv.ID)
		}
	}
	free := d.opts.PortFree
	if free == nil {
		free = xray.PortFree
	}
	ports, err := xray.AssignPorts(tags, prev, free)
	if err != nil {
		return nil, err
	}

	pl := &plan{ports: ports}
	pl.in = confgen.Input{
		Selected:       p.Selected,
		Mode:           p.Mode,
		IPv6:           d.ipv6Mode(s.IPv6),
		SmartDNS:       s.SmartDNS,
		DNSServer:      s.DNSServer,
		StrictRoute:    true, // a setting only if stage 04 finds it breaks something
		RouteWSL:       s.RouteWSL,
		LocalProxyPort: s.LocalProxyPort,
		NoTUN:          d.opts.NoTUN,
	}
	for _, srv := range p.Servers {
		cs := confgen.Server{ID: srv.ID, Outbound: srv.Outbound}
		if srv.Via == proto.ViaXray {
			cs.XrayPort = ports[srv.ID]
			pl.xray = append(pl.xray, xray.Server{Tag: srv.ID, Port: cs.XrayPort, Outbound: srv.Xray, Extra: srv.XrayExtra})
		}
		pl.in.Servers = append(pl.in.Servers, cs)
	}
	if len(pl.xray) > 0 {
		pl.in.XrayMatch = confgen.ExactPath(d.opts.Paths.Engine(xrayName))
	}
	pl.in.SelfMatch, pl.in.SelfHosts = d.selfRule()
	return pl, nil
}

// ipv6Mode is the IPv6 setting as the config gets it. "tunnel" puts IPv6
// into the TUN so that it cannot go around the VPN; on a network with no
// IPv6 way out there is nothing to go around, and an IPv6 address on the
// TUN would only make programs believe in IPv6. A connection to an IPv6
// address would then be accepted by the engine and dropped a moment later,
// since the direct way has no IPv6 to leave by: game boosters and torrent
// clients take that for a working route. Without IPv6 on the network the TUN
// is IPv4 only, as with "block", and programs are refused at once, as they
// would be without the VPN.
func (d *Daemon) ipv6Mode(setting string) string {
	if setting == proto.IPv6Tunnel && d.noV6.Load() {
		return proto.IPv6Block
	}
	return setting
}

// replan freezes the current profile and settings for the next start. It is
// cheap and is called after every change; whether the running engines need a
// restart is the caller's question.
func (d *Daemon) replan() {
	var prev map[string]int
	if cur := d.plan.Load(); cur != nil {
		prev = cur.ports
	}
	pl, err := d.planFor(d.prof, d.st.Settings, prev)
	if err != nil {
		d.opts.Logf("planning the next start: %v", err)
		return
	}
	d.planGen++
	pl.gen = d.planGen
	d.plan.Store(pl)
	d.xrayWanted = len(pl.xray) > 0

	hosts := make([]string, 0, len(d.prof.Servers))
	for _, s := range d.prof.Servers {
		hosts = append(hosts, s.Host)
	}
	if err := rules.WriteServersDNS(d.opts.Paths.RulesDir(), hosts); err != nil {
		d.opts.Logf("writing %s: %v", rules.TagServersDNS, err)
	}
}

// applyPlanChange is called when the set of servers or a setting that is
// baked into the config has changed: it replans and gets the engines onto
// the new plan.
func (d *Daemon) applyPlanChange(why string) {
	d.replan()
	if len(d.prof.Servers) == 0 {
		if d.st.VPN.Phase != proto.PhaseOff {
			d.log(proto.CatVPN, proto.LevelProblem, "Не осталось ни одного сервера — выключаю VPN.")
			d.vpnStop()
			return
		}
		d.setDesired(proto.DesiredOff)
		return
	}
	switch d.st.VPN.Phase {
	case proto.PhaseStarting, proto.PhaseOn, proto.PhaseRecovering:
		d.log(proto.CatVPN, proto.LevelInfo, "Перезапускаю VPN: "+why+".")
		d.restartEngines()
	case proto.PhaseFailed:
		// What failed may be exactly what has just been fixed.
		if d.st.VPN.Desired == proto.DesiredOn {
			d.beginStart()
		}
	}
}

func (d *Daemon) checkConfig(ctx context.Context, path string) error {
	if d.opts.CheckConfig != nil {
		return d.opts.CheckConfig(ctx, path)
	}
	exe := d.opts.Paths.Engine(boxName)
	if _, err := os.Stat(exe); err != nil {
		return err
	}
	return confgen.Check(ctx, exe, path, d.opts.Paths.Data)
}

func (d *Daemon) checkXray(ctx context.Context, path string) error {
	if d.opts.CheckXray != nil {
		return d.opts.CheckXray(ctx, path)
	}
	exe := d.opts.Paths.Engine(xrayName)
	if _, err := os.Stat(exe); err != nil {
		return err
	}
	return xray.Test(ctx, exe, path, d.opts.Paths.Data)
}

// hasXray reports whether the helper is installed. Without it the parser
// keeps to what sing-box can do alone.
func (d *Daemon) hasXray() bool {
	_, err := os.Stat(d.opts.Paths.Engine(xrayName))
	return err == nil
}

// scratch names a temporary file next to a config. The name must still end
// in ".json": Xray tells the format of a config by its extension and
// refuses a file called xray.json.new.
func scratch(path, tag string) string {
	return strings.TrimSuffix(path, ".json") + "." + tag + ".json"
}

// vet builds both configs of a plan into scratch files and runs the engines'
// own checks on them. Nothing in use is touched.
func (d *Daemon) vet(ctx context.Context, pl *plan, tag string) error {
	if err := d.vetSingBox(ctx, pl, tag); err != nil {
		return err
	}
	return d.vetXray(ctx, pl, tag)
}

func (d *Daemon) vetSingBox(ctx context.Context, pl *plan, tag string) error {
	in := pl.in
	in.Controller, in.Secret = "127.0.0.1:9", "check"
	in.Gate = &confgen.Gate{Port: 10, Password: "check"}
	raw, err := confgen.Build(in)
	if err != nil {
		return err
	}
	tmp := scratch(d.opts.Paths.RunConfig(), tag)
	defer os.Remove(tmp)
	if err := store.WriteAtomic(tmp, raw, 0o600); err != nil {
		return err
	}
	return d.checkConfig(ctx, tmp)
}

// vetSingBoxProbe runs sing-box check on a minimal probe config (servers,
// selector, endpoints, direct, gate — no .srs rule sets) for fast binary
// isolation of individual broken outbounds.
func (d *Daemon) vetSingBoxProbe(ctx context.Context, pl *plan, tag string) error {
	raw, err := confgen.BuildProbe(pl.in.Servers, "127.0.0.1:9", "check", &confgen.Gate{Port: 10, Password: "check"})
	if err != nil {
		return err
	}
	tmp := scratch(d.opts.Paths.RunConfig(), tag)
	defer os.Remove(tmp)
	if err := store.WriteAtomic(tmp, raw, 0o600); err != nil {
		return err
	}
	return d.checkConfig(ctx, tmp)
}

func (d *Daemon) vetXray(ctx context.Context, pl *plan, tag string) error {
	if len(pl.xray) == 0 {
		return nil
	}
	xraw, err := xray.Build(pl.xray)
	if err != nil {
		return err
	}
	xtmp := scratch(d.opts.Paths.XrayConfig(), tag)
	defer os.Remove(xtmp)
	if err := store.WriteAtomic(xtmp, xraw, 0o600); err != nil {
		return err
	}
	return d.checkXray(ctx, xtmp)
}

func prepareFailed(err error) error {
	reason := engine.FailConfig
	if errors.Is(err, fs.ErrNotExist) {
		reason = engine.FailMissing
	}
	return &engine.PrepareError{Reason: reason, Err: err}
}

// prepareBox runs before every sing-box start, in the supervisor's
// goroutine. It reads the plan and immutable options, never the loop's state.
func (d *Daemon) prepareBox() (engine.Launch, func(context.Context) error, error) {
	pl := d.plan.Load()
	if pl == nil || len(pl.in.Servers) == 0 {
		return engine.Launch{}, nil, prepareFailed(confgen.ErrNoServers)
	}
	// A fresh port and secret every time: yesterday's port may sit in a
	// range Windows reserved overnight, and nobody else needs the secret.
	port, err := engine.FreePort()
	if err != nil {
		return engine.Launch{}, nil, err
	}
	secret, err := engine.NewSecret()
	if err != nil {
		return engine.Launch{}, nil, err
	}
	gate, err := newGate()
	if err != nil {
		return engine.Launch{}, nil, err
	}
	in := pl.in
	in.Controller, in.Secret, in.Gate = fmt.Sprintf("127.0.0.1:%d", port), secret, gate
	raw, err := confgen.Build(in)
	if err != nil {
		return engine.Launch{}, nil, prepareFailed(err)
	}

	cfgPath := d.opts.Paths.RunConfig()
	// The working config is replaced only by one the engine has accepted.
	// One check per plan is enough: a restart after a crash builds the same
	// config with another port.
	if d.checkedBox.Load() != pl.gen {
		tmp := scratch(cfgPath, "new")
		if err := store.WriteAtomic(tmp, raw, 0o600); err != nil {
			return engine.Launch{}, nil, err
		}
		err := d.checkConfig(context.Background(), tmp)
		os.Remove(tmp)
		if err != nil {
			return engine.Launch{}, nil, prepareFailed(err)
		}
		d.checkedBox.Store(pl.gen)
	}
	if err := store.WriteAtomic(cfgPath, raw, 0o600); err != nil {
		return engine.Launch{}, nil, err
	}

	var l engine.Launch
	if d.opts.Launch != nil {
		l = d.opts.Launch(cfgPath)
	} else {
		l = engine.Launch{
			Exe: d.opts.Paths.Engine(boxName),
			// --disable-color: stderr is a pipe read by the daemon, not a terminal.
			Args: []string{"run", "-c", cfgPath, "-D", d.opts.Paths.Data, "--disable-color"},
			Dir:  d.opts.Paths.Data,
		}
	}
	api := clash.New(in.Controller, secret)
	d.api.Store(api)
	d.gate.Store(gate)
	ready := func(ctx context.Context) error {
		_, err := api.Version(ctx)
		return err
	}
	return l, ready, nil
}

// newGate picks a port and a password for an engine's gate: fresh ones
// every start, like the Clash API's.
func newGate() (*confgen.Gate, error) {
	port, err := engine.FreePort()
	if err != nil {
		return nil, err
	}
	secret, err := engine.NewSecret()
	if err != nil {
		return nil, err
	}
	return &confgen.Gate{Port: port, Password: secret}, nil
}

// prepareXray runs before every start of the helper.
func (d *Daemon) prepareXray() (engine.Launch, func(context.Context) error, error) {
	pl := d.plan.Load()
	if pl == nil || len(pl.xray) == 0 {
		return engine.Launch{}, nil, prepareFailed(errors.New("no server needs xray"))
	}
	raw, err := xray.Build(pl.xray)
	if err != nil {
		return engine.Launch{}, nil, prepareFailed(err)
	}
	cfgPath := d.opts.Paths.XrayConfig()
	if d.checkedXray.Load() != pl.gen {
		tmp := scratch(cfgPath, "new")
		if err := store.WriteAtomic(tmp, raw, 0o600); err != nil {
			return engine.Launch{}, nil, err
		}
		err := d.checkXray(context.Background(), tmp)
		os.Remove(tmp)
		if err != nil {
			return engine.Launch{}, nil, prepareFailed(err)
		}
		d.checkedXray.Store(pl.gen)
	}
	if err := store.WriteAtomic(cfgPath, raw, 0o600); err != nil {
		return engine.Launch{}, nil, err
	}

	port := pl.xray[0].Port
	var l engine.Launch
	if d.opts.LaunchXray != nil {
		l = d.opts.LaunchXray(cfgPath, port)
	} else {
		l = engine.Launch{
			Exe:  d.opts.Paths.Engine(xrayName),
			Args: []string{"run", "-c", cfgPath},
			Dir:  d.opts.Paths.Data,
		}
	}
	// Xray has no API of ours to ask; listening on its first port is the
	// sign that it has read the config and is serving.
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	ready := func(ctx context.Context) error {
		dialer := net.Dialer{Timeout: time.Second}
		c, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		return c.Close()
	}
	return l, ready, nil
}

type engineRoute struct {
	server string
	mode   string
}

func (d *Daemon) wantedRoute() engineRoute {
	return engineRoute{server: d.prof.Selected, mode: confgen.ClashMode(d.prof.Mode)}
}

// Only the loop starts a write. If the choice changes during a write, its
// completion picks up the latest profile, skipping intermediate clicks.
// Startup goes through here too: cache.db can override the generated config.
func (d *Daemon) syncEngine() {
	api := d.api.Load()
	if api == nil || !d.live.Load() || d.st.VPN.RouteSync == "applying" {
		return
	}
	want, prev := d.wantedRoute(), d.applied
	if want == prev && d.st.VPN.RouteSync == "" {
		return
	}
	d.st.VPN.RouteSync = "applying"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := applyRoute(ctx, api, prev, want)
		d.post(func() {
			// A reply from the previous process cannot confirm a new one.
			if !d.live.Load() || d.api.Load() != api {
				return
			}
			d.st.VPN.RouteSync = ""
			d.applied = want
			if err != nil {
				d.opts.Logf("applying engine route: %v", err)
				d.applied = engineRoute{} // the engine may have applied only part of it
			}
			if want != d.wantedRoute() {
				d.syncEngine()
			} else if err != nil {
				d.st.VPN.RouteSync = "failed"
				d.log(proto.CatVPN, proto.LevelProblem, "Движок не подтвердил сервер и режим. Перезапусти VPN.")
			}
			d.touch()
		})
	}()
}

func applyRoute(ctx context.Context, api *clash.Client, prev, want engineRoute) error {
	if want.mode != prev.mode {
		cur, _, err := api.Mode(ctx)
		if err != nil || !strings.EqualFold(cur, want.mode) {
			if err := api.SetMode(ctx, want.mode); err != nil {
				return err
			}
			// A successful PATCH alone does not mean the mode changed.
			cur, _, err = api.Mode(ctx)
			if err != nil {
				return err
			}
			if !strings.EqualFold(cur, want.mode) {
				return fmt.Errorf("mode %q, want %q", cur, want.mode)
			}
			if err := api.CloseAll(ctx); err != nil {
				return err
			}
		}
	}
	if want.server != prev.server && want.server != "" {
		if err := api.SwitchTo(ctx, confgen.SelectorTag, want.server); err != nil {
			return err
		}
		px, err := api.Proxies(ctx)
		if err != nil {
			return err
		}
		if got := px[confgen.SelectorTag].Now; got != want.server {
			return fmt.Errorf("selector %q, want %q", got, want.server)
		}
	}
	return nil
}
