package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/identity"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/launch"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/startup"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/uncaptured"
)

// DocsURL is docs/install.md on GitHub; doctor links each check to its section there.
const DocsURL = "https://github.com/brutally-Honest/llm-gateway/blob/main/docs/install.md"

// Level is a check's result.
type Level string

// The three results (spec AC21).
const (
	Pass Level = "pass"
	Warn Level = "warn"
	Fail Level = "fail"
)

// Result is one doctor check.
type Result struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Level  Level  `json:"level"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
	Link   string `json:"link"`
}

// DoctorOptions are `gateway doctor`'s flags.
type DoctorOptions struct {
	JSON bool
}

// anchor is the docs/install.md section of a check: "### Check: <id>".
func anchor(id string) string { return DocsURL + "#check-" + id }

// Doctor runs `gateway doctor` and returns its exit code: non-zero on any fail (AC21).
func Doctor(e *Env, c Client, o DoctorOptions) int {
	results := Diagnose(e, c)
	failed := false
	for _, r := range results {
		failed = failed || r.Level == Fail
	}
	if o.JSON {
		out, _ := json.MarshalIndent(struct {
			OK     bool     `json:"ok"`
			Checks []Result `json:"checks"`
		}{!failed, results}, "", "  ")
		e.printf("%s\n", out)
	} else {
		width := 0
		for _, r := range results {
			width = max(width, utf8.RuneCountInString(r.Name))
		}
		for _, r := range results {
			e.hang(e.mark(mark(r.Level))+" "+pad(r.Name, width)+"  ", r.Detail)
			if r.Level != Pass {
				rest := strings.Repeat(" ", 2+width+2)
				e.hang(rest+"fix: ", r.Fix)
				e.hang(rest, r.Link)
			}
		}
		if failed {
			e.printf("\nSome checks failed.\n")
		} else {
			e.printf("\nAll required checks pass.\n")
		}
	}
	if failed {
		return ExitStopped
	}
	return ExitOK
}

// mark is the marker of a check's level: ✓ pass, – warn (the gateway works), ! fail.
func mark(l Level) string {
	switch l {
	case Pass:
		return markOK
	case Warn:
		return markOff
	default:
		return markTodo
	}
}

// Diagnose is every check: the preflight's (with no offers) and the live install's (AC22).
func Diagnose(e *Env, c Client) []Result {
	p := paths(e, c)
	st, stErr := readState(p.State)
	noService := st != nil && st.Service == nil
	pre := runPreflight(e, c, checkOpts{noService: noService})
	var out []Result
	add := func(id, name string, lvl Level, detail, fix string) {
		out = append(out, Result{ID: id, Name: name, Level: lvl, Detail: detail, Fix: fix, Link: anchor(id)})
	}

	for _, d := range pre.Deps {
		if d.ID == "ports" {
			continue // the listeners check below covers a running gateway's ports
		}
		lvl := Pass
		switch {
		case d.Skipped:
			lvl = Warn
		case !d.Found && d.Required:
			lvl = Fail
		case !d.Found:
			lvl = Warn
		}
		fix := d.Manual
		if fix == "" && d.Pkg != "" {
			if cmd := pkgCommand(pre.PkgMgr, d.Pkg, e.Root); cmd != "" {
				fix = cmd + " (or run gateway install --install-deps)"
			} else {
				fix = manualPkgSteps(e.GOOS, d.Pkg)
			}
		}
		if d.Skipped {
			fix = "run gateway install without --no-service to start it at login"
		}
		detail := d.Detail
		if !d.Found && d.Meaning != "" && !d.Skipped {
			detail += " — " + d.Meaning
		}
		add(d.ID, d.Name, lvl, detail, fix)
	}

	// The binary.
	if path, err := e.LookPath("gateway"); err != nil {
		lvl := Fail
		if _, serr := os.Stat(p.Binary); serr == nil {
			lvl = Warn
		}
		add("binary", "gateway on PATH", lvl, "not on PATH (version "+ShownVersion(e.Version)+")",
			"add "+p.tilde(p.BinDir)+" to PATH, or run "+p.tilde(p.Binary)+" install (it adds the line to your shell's startup file), then open a new terminal")
	} else if rp, _ := filepath.EvalSymlinks(path); rp != p.Binary && path != p.Binary && !sameFile(path, p.Binary) {
		add("binary", "gateway on PATH", Warn, p.tilde(path)+" comes before "+p.tilde(p.Binary)+" (version "+ShownVersion(e.Version)+")",
			"remove the other copy, or put "+p.tilde(p.BinDir)+" first on PATH")
	} else {
		add("binary", "gateway on PATH", Pass, p.tilde(path)+" (version "+ShownVersion(e.Version)+")", "")
	}

	// The config.
	cfg := config.Defaults()
	cfgOK := false
	if _, ok, _ := readMaybe(p.Config); !ok {
		add("config", "Config", Fail, p.tilde(p.Config)+" not found", "run gateway install (it writes a default config)")
	} else if loaded, err := e.LoadConfig(p.Config); err != nil {
		add("config", "Config", Fail, p.tilde(p.Config)+": "+err.Error(), "fix the key named, see config.example.yaml")
	} else {
		cfg, cfgOK = loaded, true
		// LoadConfig already refuses a listener off loopback; this is the same rule,
		// for a loader that does not (spec 022).
		if e := config.CheckListeners(cfg); e != nil {
			add("config", "Config", Fail, p.tilde(p.Config)+": "+e.Message(), "fix the key named, see config.example.yaml")
		} else {
			add("config", "Config", Pass, p.tilde(p.Config)+" valid, loopback only", "")
		}
	}

	// How long data is kept (spec 075).
	if cfgOK {
		add("keep-days", "Keep data", Pass, keepDetail(e, cfg), "")
	}

	// The service.
	svc := e.service()
	if noService {
		add("service", "Login service", Warn, "not installed (--no-service): the gateway won't start at login",
			"run gateway install without --no-service, or start it by hand: "+manualStart(p))
	} else if svc.Kind() != "none" {
		s := svc.Status(p)
		loopErr, looping := startupLoop(e, p, cfg, cfgOK)
		switch {
		case s.Installed && s.Loaded && looping:
			// Running or not at this instant, it is failing its start every few seconds
			// (spec 025 AC5): the error says why, the state alone would not.
			add("service", "Login service", Fail, "service is restarting after a startup error: "+loopErr,
				"fix the error named (see the log: "+svc.LogHint(p)+"); the service tries again every "+
					strconv.Itoa(int(startup.Wait.Seconds()))+" s on its own")
		case !s.Installed:
			add("service", "Login service", Fail, p.tilde(svc.File(p))+" not found", "run gateway install")
		case !s.Loaded:
			add("service", "Login service", Fail, "installed, not loaded", "run: "+svc.LoadHint(p))
		case !s.Running:
			add("service", "Login service", Fail, "loaded, not running", "see the log: "+svc.LogHint(p)+"; then run: "+svc.StartHint(p))
		case !s.AtLogin:
			add("service", "Login service", Warn, "running, but not started at login", "run gateway install (it enables the service)")
		default:
			add("service", "Login service", Pass, svc.Kind()+": installed, running, starts at login", "")
		}
	}

	// The stop limit the installed unit or plist gives the gateway (spec 052 AC2).
	if !noService && cfgOK && svc.Kind() != "none" {
		if r, ok := stopLimitCheck(svc, p, cfg); ok {
			out = append(out, r)
		}
	}

	// The listeners.
	out = append(out, listenerChecks(e, cfg, cfgOK)...)

	// The identity of the gateway on the API address.
	out = append(out, identityCheck(e, p, svc, cfg, cfgOK, st))

	// The settings file.
	if data, ok, _ := readMaybe(p.Settings); !ok {
		add("settings", c.Name+" settings", Fail, p.tilde(p.Settings)+" not found", "run gateway install")
	} else if !cfgOK {
		// Not the defaults: install refuses an invalid config, so it is no fix yet.
		add("settings", c.Name+" settings", Warn, "not checked: the config does not load", "fix the config, then run gateway doctor again")
	} else if why := c.CheckSettings(data, c.Settings(cfg, pre.SandboxOK()), cfg); why != "" {
		add("settings", c.Name+" settings", Fail, p.tilde(p.Settings)+" differs from what this config and machine give: "+why,
			"run gateway install (it rewrites the settings file from your config)")
	} else {
		add("settings", c.Name+" settings", Pass, p.tilde(p.Settings)+" matches what this config and machine give (points at "+cfg.ListenAddr+")", "")
	}

	// The hint headers (spec 070 AC19): a gap is a warning, the rest of the file still passes.
	if data, ok, _ := readMaybe(p.Settings); ok && cfgOK && c.HintAdvice != nil {
		if why := c.HintAdvice(data); why != "" {
			add("settings-hint", c.Name+" hint headers", Warn, p.tilde(p.Settings)+" differs from what this config gives: "+why+
				"; without it the client's own helper calls are not labelled, so they may count under the wrong agent",
				"run gateway install (it rewrites the settings file from your config)")
		} else {
			add("settings-hint", c.Name+" hint headers", Pass, p.tilde(p.Settings)+" sets the variable the agent labels need", "")
		}
	}

	// A sandbox the user turned on themselves (spec 065 AC16).
	if cfgOK {
		if r, found := userSandboxCheck(e, c, p, cfg); found {
			out = append(out, r)
		}
	}

	// The shell function.
	out = append(out, functionChecks(e, c, p, st)...)
	if r, found := launchCheck(e, c, p, cfg); found {
		out = append(out, r)
	}

	// Hooks.
	hooks := "http://" + cfg.ListenAddr + c.HooksPath
	if code, err := e.HTTPStatus(hooks); err != nil {
		add("hooks", "Hooks", Fail, hooks+" unreachable", "start the gateway (see Login service)")
	} else if code == 404 {
		add("hooks", "Hooks", Fail, hooks+" answered 404", "upgrade the gateway: run install.sh again")
	} else {
		add("hooks", "Hooks", Pass, hooks+" reachable", "")
	}

	// The desktop app's sessions (spec 076 AC7).
	out = append(out, appChecks(e, c, p, st, cfg, cfgOK)...)

	// Runs that missed the gateway (spec 051 AC20).
	if r, found := uncapturedCheck(e, cfg, cfgOK, st); found {
		out = append(out, r)
	}

	// The store.
	out = append(out, storeCheck(e, p, cfg))
	if r, found := smallerCheck(e, p, cfg, cfgOK); found {
		out = append(out, r)
	}

	// Leftovers of an older install.
	out = append(out, leftoverCheck(e, c, p, st))

	if stErr != nil {
		add("state", "Install state", Warn, stErr.Error(), brokenFix)
	}
	return out
}

// keepDetail is the number of days data is kept: the config's, or the one the running
// gateway says its environment sets, which wins over the file.
func keepDetail(e *Env, cfg config.Config) string {
	if e.Fetch != nil {
		var h observability.Health
		body, err := e.Fetch("http://" + cfg.ListenAddr + "/healthz")
		if err == nil && json.Unmarshal([]byte(body), &h) == nil && h.Keep != nil && h.Keep.Source == keepdays.SourceEnv {
			return keepText(h.Keep.Days) + " (set by " + keepdays.EnvName + ", which wins over the config file)"
		}
	}
	return keepText(cfg.Capture.KeepDays) + " (change it: gateway keep-days)"
}

var (
	unitStopLimit  = regexp.MustCompile(`(?m)^TimeoutStopSec=([0-9]+)\s*$`)
	plistStopLimit = regexp.MustCompile(`<key>ExitTimeOut</key>\s*<integer>([0-9]+)</integer>`)
)

// readStopLimit is the stop limit in seconds written in the installed service file.
func readStopLimit(svc ServiceManager, p Paths) (int, bool) {
	data, err := os.ReadFile(svc.File(p))
	if err != nil {
		return 0, false
	}
	re := unitStopLimit
	if svc.Kind() == "launchd" {
		re = plistStopLimit
	}
	m := re.FindSubmatch(data)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(string(m[1]))
	return n, err == nil
}

// stopLimitCheck warns when the installed stop limit is below what shutdown_timeout needs,
// or cannot be read (a hand-edited file): a stop that takes the full time is killed
// during the capture drain and loses queued captures (spec 052 AC2, E2). found is false
// when there is no service file to read; the Login service check says so.
func stopLimitCheck(svc ServiceManager, p Paths, cfg config.Config) (Result, bool) {
	if _, err := os.Stat(svc.File(p)); err != nil {
		return Result{}, false
	}
	r := Result{ID: "stop-limit", Name: "Stop limit", Link: anchor("stop-limit")}
	need := stopLimitS(cfg.ShutdownTimeout)
	have, ok := readStopLimit(svc, p)
	switch {
	case !ok:
		r.Level = Warn
		r.Detail = "could not read the stop limit in " + p.tilde(svc.File(p)) + "; shutdown_timeout " + cfg.ShutdownTimeout.String() + " needs " + strconv.Itoa(need) + " s"
		r.Fix = "run gateway install"
	case have < need:
		r.Level = Warn
		r.Detail = fmt.Sprintf("the service is stopped after %d s, but shutdown_timeout %s needs %d s: a slow stop is killed during the capture drain", have, cfg.ShutdownTimeout, need)
		r.Fix = "run gateway install"
	default:
		r.Level = Pass
		r.Detail = fmt.Sprintf("%d s, enough for shutdown_timeout %s", have, cfg.ShutdownTimeout)
	}
	return r, true
}

// uiHealthPath is the UI listener's health route.
const uiHealthPath = "/api/health"

// uiWarmupGrace is how long after a start a silent UI counts as still starting, not broken.
// The UI serves as soon as it binds its port (spec 030), so the grace covers a gateway that
// is still starting; 120 s leaves room for a slow start.
const uiWarmupGrace = 120 * time.Second

var startTimeLine = regexp.MustCompile(`(?m)^process_start_time_seconds ([0-9.e+]+)$`)

// uiWarming judges a UI that does not answer while the API does: the gateway may still be
// starting, so within uiWarmupGrace of the gateway's start it is a warn, after it a fail. The start comes from process_start_time_seconds on the API's
// /metrics (023 research D26).
func uiWarming(e *Env, cfg config.Config, r Result, addr string) Result {
	var started time.Time
	if e.Fetch != nil {
		if body, err := e.Fetch("http://" + cfg.ListenAddr + "/metrics"); err == nil {
			if m := startTimeLine.FindStringSubmatch(body); m != nil {
				if f, perr := strconv.ParseFloat(m[1], 64); perr == nil {
					started = time.Unix(0, int64(f*float64(time.Second)))
				}
			}
		}
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	switch {
	case started.IsZero():
		r.Level = Warn
		r.Detail = addr + " not answering yet while the API does: most likely warming up"
		r.Fix = "the gateway may still be starting: wait a few seconds and run doctor again; if it still fails, see the gateway's log"
	case now().Sub(started) < uiWarmupGrace:
		r.Level = Warn
		r.Detail = fmt.Sprintf("%s warming up, about %d s since the gateway started", addr, int(now().Sub(started).Round(time.Second).Seconds()))
		r.Fix = "the gateway may still be starting: wait a few seconds and run doctor again"
	default:
		r.Level = Fail
		r.Detail = fmt.Sprintf("%s does not answer, %d s after the gateway started", addr, int(now().Sub(started).Round(time.Second).Seconds()))
		r.Fix = "past the start-up grace: see the gateway's log (Login service) and check ui.listen_addr in the config"
	}
	return r
}

// identityCheck runs the check the claude function runs: the program on the API address
// must prove it holds the token the install recorded (spec 053 #11). The detail is the
// reason text `gateway probe` prints.
// startFix is the command that (re)starts the gateway under its login service in the
// state the service is in now, and whether the service is loaded: the start hint for a
// loaded job, the load hint for an installed job the manager does not know (launchd after
// `launchctl bootout`, spec 056 AC10), and "gateway install" when it is not installed.
// "" when there is no login service.
func startFix(svc ServiceManager, p Paths) (string, bool) {
	if svc.Kind() == "none" {
		return "", false
	}
	switch s := svc.Status(p); {
	case !s.Installed:
		return "gateway install", false
	case !s.Loaded:
		return svc.LoadHint(p), false
	}
	return svc.StartHint(p), true
}

func identityCheck(e *Env, p Paths, svc ServiceManager, cfg config.Config, cfgOK bool, st *State) Result {
	r := Result{ID: "identity", Name: "Gateway identity", Link: anchor("identity")}
	switch {
	case st == nil || st.Token == "":
		r.Level, r.Detail = Warn, "no identity token recorded: this install is from before the check"
		r.Fix = "run gateway install"
	case !cfgOK:
		r.Level, r.Detail = Warn, "not checked: the config does not load"
		r.Fix = "fix the config, then run gateway doctor again"
	case e.Identity == nil:
		r.Level, r.Detail = Warn, "not checked on this machine"
		r.Fix = "run gateway install"
	default:
		err := e.Identity("http://"+cfg.ListenAddr, st.Token)
		switch {
		case err == nil:
			r.Level, r.Detail = Pass, "the gateway on "+cfg.ListenAddr+" proved its identity"
		case errors.Is(err, identity.NotAnswering):
			r.Level, r.Detail = Fail, err.Error()
			switch hint, loaded := startFix(svc, p); {
			case hint == "":
				r.Fix = "start the gateway (see Login service)"
			case !loaded:
				r.Fix = "start the gateway: run " + hint
			default:
				r.Fix = "start the gateway: " + hint
			}
		case freshTokenFixes(err):
			// The gateway writes a new private token each time it starts (spec 053 F6).
			r.Level, r.Detail = Fail, err.Error()
			switch hint, loaded := startFix(svc, p); {
			case hint == "":
				r.Fix = "restart the gateway; it writes a fresh private token"
			case !loaded:
				// Something answers, but the login service is not loaded: a gateway
				// started by hand. Its replacement is the service.
				r.Fix = "stop the gateway you started by hand, then run " + hint + "; it writes a fresh private token"
			default:
				r.Fix = "restart the gateway (" + hint + "); it writes a fresh private token"
			}
		default:
			r.Level, r.Detail = Fail, err.Error()
			r.Fix = "restart the gateway with gateway install; if it persists, another program may hold " + cfg.ListenAddr
		}
	}
	return r
}

func listenerChecks(e *Env, cfg config.Config, cfgOK bool) []Result {
	type l struct {
		id, name, addr string
		health         string // the health path, "" for a TCP connect
	}
	ls := []l{{"listener-api", "API listener", cfg.ListenAddr, "/healthz"}}
	if config.UIServed(cfg) {
		// The UI's own health route; it has no /healthz (spec 009).
		ls = append(ls, l{"listener-ui", "UI listener", cfg.UI.ListenAddr, uiHealthPath})
	}
	if config.ProxiesServed(cfg) {
		ls = append(ls, l{"listener-http-proxy", "HTTP proxy", cfg.Effects.Network.HTTPProxyAddr, ""})
		if cfg.Effects.Network.SocksProxyAddr != "" {
			ls = append(ls, l{"listener-socks", "SOCKS proxy", cfg.Effects.Network.SocksProxyAddr, ""})
		}
	}
	var out []Result
	apiUp := false
	for _, x := range ls {
		r := Result{ID: x.id, Name: x.name, Link: anchor("listeners")}
		ok := false
		if x.health != "" {
			code, err := e.HTTPStatus("http://" + x.addr + x.health)
			ok = err == nil && code == 200
		} else {
			ok = e.Dial(x.addr)
		}
		if x.id == "listener-api" {
			apiUp = ok
		}
		if ok {
			r.Level, r.Detail = Pass, x.addr+" answers"
		} else if x.id == "listener-ui" && apiUp {
			r = uiWarming(e, cfg, r, x.addr)
		} else {
			r.Level, r.Detail = Fail, x.addr+" does not answer"
			r.Fix = "start the gateway (see Login service); if it runs, check the port in the config"
			if x.id == "listener-ui" {
				r.Fix = "start the gateway (see Login service); if it runs, check ui.listen_addr in the config"
			}
			if !cfgOK {
				r.Fix = "fix the config first"
			}
		}
		out = append(out, r)
		if x.id == "listener-api" && ok {
			// one read of /healthz feeds both checks
			if h, found := readHealth(e, cfg); found {
				out = append(out, captureHealth(h))
				if w, warn := watchLimits(h); warn {
					out = append(out, w)
				}
			}
		}
	}
	return out
}

// readHealth fetches and parses the API's /healthz body; false when there is no usable one.
func readHealth(e *Env, cfg config.Config) (observability.Health, bool) {
	var h observability.Health
	if e.Fetch == nil {
		return h, false
	}
	body, err := e.Fetch("http://" + cfg.ListenAddr + "/healthz")
	if err != nil {
		return h, false
	}
	if json.Unmarshal([]byte(body), &h) != nil || (h.Status != "ok" && h.Status != "degraded") || h.Since.IsZero() {
		return h, false
	}
	return h, true
}

// watchLimits warns when the gateway marked folders too big to watch (spec 052 AC21): the
// file sensor stopped tracking them for those sessions. found is false when none are
// marked, so doctor stays silent.
func watchLimits(h observability.Health) (Result, bool) {
	if h.UnwatchedFolders == 0 {
		return Result{}, false
	}
	return Result{
		ID: "watch-limits", Name: "Folders too big to watch", Link: anchor("watch-limits"), Level: Warn,
		Detail: fmt.Sprintf("%d folder(s) without git went past effects.files.max_files or scan_budget; their file changes are not tracked for those sessions until the mark expires (effects.files.snapshot_retention) or the gateway restarts", h.UnwatchedFolders),
		Fix:    "work in a git folder or a smaller one, or raise effects.files.max_files and scan_budget in the config and restart the gateway (docs/install.md, Check: watch-limits)",
	}, true
}

// captureHealth reports what capture has lost since the gateway started, from the
// /healthz body readHealth parsed (spec 045 D11). readHealth says nothing when there is
// no Fetch, no answer, or a body that is not the health shape (an older gateway answered
// {"status":"ok"} alone), so doctor stays silent rather than guess.
func captureHealth(h observability.Health) Result {
	r := Result{ID: "capture-health", Name: "Capture health", Link: anchor("capture-health")}
	since := h.Since.UTC().Format(time.RFC3339)
	if h.Status == "ok" {
		r.Level, r.Detail = Pass, "no capture data lost since "+since
		return r
	}
	r.Level = Warn
	r.Detail = fmt.Sprintf("%d lost since %s: %s (hook events dropped %d, captures dropped %d, store writes failed %d, blob writes failed %d)",
		h.Lost, since, h.Reason, h.Counts.HookEventsDropped, h.Counts.CapturesDropped, h.Counts.StoreWriteFailures, h.Counts.BlobWriteFailures)
	r.Fix = "see the gateway's log for the cause (docs/observability.md, Capture health); counts are since start, a restart clears them once the cause is fixed"
	return r
}

func functionChecks(e *Env, c Client, p Paths, st *State) []Result {
	r := Result{ID: "function", Name: c.Binary + " function", Link: anchor("function")}
	_, rc := shellRC(e)
	if rc == "" {
		r.Level, r.Detail = Warn, "shell is not zsh or bash: cannot check"
		r.Fix = "add the function by hand (docs/install.md)"
		return []Result{r}
	}
	f := readRC(rc, c.Binary)
	n := len(f.defs)
	if f.block != nil {
		n++
	}
	switch {
	case n > 1:
		r.Level, r.Detail = Fail, fmt.Sprintf("defined %d times in %s", n, p.tilde(rc))
		r.Fix = "run gateway install and let it replace the hand-written one, or delete one by hand"
	case f.block != nil:
		r.Level, r.Detail = Pass, "managed block in "+p.tilde(rc)
	case n == 1:
		r.Level, r.Detail = Warn, "hand-written in "+p.tilde(rc)+" (not managed by install)"
		r.Fix = "run gateway install and let it replace it"
	default:
		r.Level, r.Detail = Fail, "not found in "+p.tilde(rc)
		r.Fix = "run gateway install"
		if st != nil && st.Shell == nil {
			r.Level, r.Fix = Warn, "installed with --no-shell: add it by hand, or run gateway install"
		}
	}
	return []Result{r}
}

// sandboxConflict says why commands' network traffic does not reach the gateway although
// network effects are on, and what to do: a settings file the gateway does not write turns
// the client's sandbox on, and the gateway's config leaves it off, so the sandbox runs with a
// network filter of its own. "" when there is no such file. The other way round, the config
// on and the user's settings silent, is what the gateway's settings file is for.
func sandboxConflict(e *Env, c Client, p Paths, cfg config.Config) (why, fix string) {
	if c.SandboxOn == nil || !config.ProxiesServed(cfg) || cfg.Effects.Network.Sandbox {
		return "", ""
	}
	var files []string
	for _, f := range c.SandboxOn(e) {
		s := p.tilde(f.Path)
		if f.Dir != "" {
			s += " (for sessions started in " + p.tilde(f.Dir) + ")"
		}
		files = append(files, s)
	}
	if len(files) == 0 {
		return "", ""
	}
	return "the sandbox is on in " + strings.Join(files, " and in ") + ", but the gateway's sandbox setting is off, so commands' network traffic is blocked or not seen",
		"set effects.network.sandbox: true in " + p.tilde(p.Config) + " and run gateway install (the gateway's proxy then lets every host through), or turn the sandbox off in the file named"
}

// userSandboxCheck is sandboxConflict as a check. found is false when network effects are
// off: then nothing of a command's traffic is expected here.
func userSandboxCheck(e *Env, c Client, p Paths, cfg config.Config) (Result, bool) {
	if c.SandboxOn == nil || !config.ProxiesServed(cfg) {
		return Result{}, false
	}
	r := Result{ID: "user-sandbox", Name: "Sandbox setting", Link: anchor("user-sandbox"), Level: Pass}
	why, fix := sandboxConflict(e, c, p, cfg)
	switch {
	case why != "":
		r.Level, r.Detail, r.Fix = Warn, why, fix
	case cfg.Effects.Network.Sandbox:
		r.Detail = "effects.network.sandbox is true: the gateway's settings file sets the sandbox up"
	default:
		r.Detail = "off in the gateway's config, and no settings file of yours turns it on"
	}
	return r, true
}

// launchCheck says whether the installed function tags each launch, so that a connection
// goes to its own session however many run at once (spec 065). found is false when there is
// no function to look at: the function check says so.
func launchCheck(e *Env, c Client, p Paths, cfg config.Config) (Result, bool) {
	_, rc := shellRC(e)
	if rc == "" || c.TagsLaunches == nil {
		return Result{}, false
	}
	f := readRC(rc, c.Binary)
	at := f.block
	if at == nil && len(f.defs) > 0 {
		at = &f.defs[0]
	}
	if at == nil {
		return Result{}, false
	}
	r := Result{ID: "launches", Name: "Launch tags", Link: anchor("launches")}
	tags := c.TagsLaunches(f.text(*at))
	switch err := launch.Check(p.Launches); {
	case !tags && !config.ProxiesServed(cfg):
		r.Level, r.Detail = Pass, "the "+c.Binary+" function does not tag launches; not needed while network effects are off"
	case !tags:
		r.Level, r.Detail = Warn, "the "+c.Binary+" function does not tag launches: with two or more sessions at once, their network connections are listed as unassigned"
		r.Fix = "run gateway install, then open a new terminal"
	case err != nil:
		r.Level, r.Detail = Warn, "the "+c.Binary+" function tags launches, but their settings files cannot be written: "+launch.Reason(err)
		r.Fix = "make " + p.tilde(p.Launches) + " a folder that you own and can write"
	default:
		r.Level, r.Detail = Pass, "the "+c.Binary+" function tags each launch, so its network connections go to its own session"
	}
	return r, true
}

func storeCheck(e *Env, p Paths, cfg config.Config) Result {
	r := Result{ID: "store", Name: "Store", Link: anchor("store")}
	dir := cfg.Capture.Dir
	if dir == "" {
		dir = p.DataDir
	}
	if _, err := os.Stat(dir); err != nil {
		r.Level, r.Detail = Warn, p.tilde(dir)+" does not exist yet"
		r.Fix = "start the gateway: it creates the store on its first start"
		return r
	}
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		r.Level, r.Detail, r.Fix = Fail, p.tilde(dir)+" not writable", "make the folder writable by you"
		return r
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	size := dirSize(dir)
	free, ok := e.FreeBytes(dir)
	r.Level = Pass
	r.Detail = fmt.Sprintf("%s writable, %s used", p.tilde(dir), humanBytes(size))
	if ok {
		r.Detail += ", " + humanBytes(free) + " free"
		if free < 1<<30 {
			r.Level, r.Fix = Warn, "free some disk space: under 1 GiB left"
		}
	}
	need, err := shrinkNeed(dir)
	switch {
	case errors.Is(err, store.ErrUpgrading):
		r.Level, r.Detail = Warn, r.Detail+"; it is being upgraded right now"
		r.Fix = "wait until that is done: the gateway answers after it"
	case errors.Is(err, store.ErrOldSchema):
		r.Level, r.Detail = Warn, r.Detail+"; an older gateway wrote it"
		r.Fix = "run gateway install: it upgrades the store"
	case err == nil && need > 0:
		r.Level, r.Detail = Warn, r.Detail+"; it is upgraded and complete, but its file is not smaller yet"
		r.Fix = "restart the gateway: it tries again before it answers"
		if ok && free < need {
			r.Fix = "free some disk space, about " + humanBytes(need) + " is needed, then restart the gateway"
		}
	}
	return r
}

func leftoverCheck(e *Env, c Client, p Paths, st *State) Result {
	r := Result{ID: "leftover", Name: "Older install", Link: anchor("leftover")}
	var found []string
	if file := e.service().File(p); file != "" {
		if data, ok, _ := readMaybe(file); ok && !st.owns(file) && !strings.Contains(string(data), managedMark) {
			found = append(found, p.tilde(file)+" (not made by install)")
		}
	}
	_, rc := shellRC(e)
	for _, f := range append([]string{rc}, otherRCs(e, rc)...) {
		if f == "" {
			continue
		}
		if rf := readRC(f, c.Binary); len(rf.defs) > 0 {
			found = append(found, fmt.Sprintf("a hand-written %s function in %s (line %d)", c.Binary, p.tilde(f), rf.defs[0].Start+1))
		}
	}
	if len(found) == 0 {
		r.Level, r.Detail = Pass, "none found"
		return r
	}
	r.Level, r.Detail = Warn, strings.Join(found, "; ")
	r.Fix = "run gateway install to replace it in your shell's file; remove one in another shell's file by hand"
	return r
}

// startupLoop reports the startup error the service's gateway last recorded, if its
// start failed within the last few waits and the API does not answer now (spec 025 AC5).
func startupLoop(e *Env, p Paths, cfg config.Config, cfgOK bool) (string, bool) {
	if p.StartupError == "" {
		return "", false
	}
	r, err := startup.Read(p.StartupError)
	if err != nil {
		return "", false
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	if !startup.Restarting(r, now()) {
		return "", false
	}
	if cfgOK && e.HTTPStatus != nil {
		if code, err := e.HTTPStatus("http://" + cfg.ListenAddr + "/healthz"); err == nil && code == 200 {
			return "", false // it started since: the record is from before
		}
	}
	return r.Error, true
}

// uncapturedCheck counts the runs the shell function recorded because the gateway did not
// answer (spec 051 AC20). With the gateway up it counts those since its last start, read
// from /healthz; with it down, every line, and says which (E15). found is false for an
// install from before 051, which has no record path, so doctor shows nothing rather than
// a 0 it cannot vouch for (E14).
func uncapturedCheck(e *Env, cfg config.Config, cfgOK bool, st *State) (Result, bool) {
	if st == nil || st.Uncaptured == "" {
		return Result{}, false
	}
	r := Result{ID: "uncaptured", Name: "Uncaptured runs", Link: anchor("uncaptured")}
	var since time.Time
	if cfgOK && e.Fetch != nil {
		if body, err := e.Fetch("http://" + cfg.ListenAddr + "/healthz"); err == nil {
			var h observability.Health
			if json.Unmarshal([]byte(body), &h) == nil {
				since = h.Since
			}
		}
	}
	n, err := uncaptured.Count(st.Uncaptured, since)
	if err != nil {
		r.Level, r.Detail = Warn, "could not read "+st.Uncaptured+": "+err.Error()
		r.Fix = "check the file's permissions; the claude function only appends to it"
		return r, true
	}
	when := "since the gateway started at " + since.UTC().Format(time.RFC3339)
	if since.IsZero() {
		when = "in total (the gateway is not answering, so this counts every run ever recorded)"
	}
	r.Detail = fmt.Sprintf("%d %s missed the gateway %s", n, plural(n, "run", "runs"), when)
	r.Level = Pass
	if n > 0 {
		r.Level = Warn
		r.Fix = "keep the gateway running (see Login service); a run that misses it is not captured"
	}
	return r, true
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// freshTokenFixes says a restart fixes the reason: the token file is refused, or the
// gateway's answer does not match it. A refused folder is not: the gateway cannot write a
// token into it either.
func freshTokenFixes(err error) bool {
	for _, r := range []identity.Reason{identity.TokenMissing, identity.TokenNotFile, identity.TokenNotYours,
		identity.TokenReadable, identity.TokenWrongSize, identity.WrongAnswer, identity.NoGatewayToken} {
		if errors.Is(err, r) {
			return true
		}
	}
	return false
}
