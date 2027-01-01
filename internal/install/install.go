package install

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/configedit"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Exit codes of the three commands.
const (
	ExitOK      = 0
	ExitStopped = 1 // a check failed, a dependency is missing or the user said no
	ExitUsage   = 2
)

// InstallOptions are `gateway install`'s flags.
type InstallOptions struct {
	Yes, InstallDeps, NoShell, NoService, Check, DryRun bool
	// AppSessions and NoAppSessions answer the question about recording app sessions.
	AppSessions, NoAppSessions bool
	// KeepDays answers the question about how long data is kept, 0 for forever; nil: not given.
	KeepDays *int
}

// change is one file the plan writes.
type change struct {
	label    string
	path     string
	old      []byte
	exists   bool
	data     []byte
	copyFrom string // the binary: copied from this path instead of data
	backup   bool   // keep a .bak of old first
	// private is the config: written 0600 in a 0700 folder.
	private bool
	// modeFix says the private file or its folder is looser than that, so the change
	// counts even when the content is the same.
	modeFix bool
	// tightenOnly says an existing private file is never rewritten: apply only chmods the
	// folder and the file (through a symlink too, so its real target is tightened).
	tightenOnly bool
	// viaLink says the file may be the user's symlink: it is written through the link,
	// which stays.
	viaLink bool
	// afterState says the change is made once the state is written: a run that is stopped
	// between the two then has the record of what it was about to add.
	afterState bool
	// view, when set, reduces old and data to what may be printed before they are diffed.
	view func([]byte) []byte
	// blockOf, when set, is the client's binary: the file is a shell startup file, and its
	// diff shows no context line outside the managed block, so none of the user's own lines
	// is printed as context (spec 053 F9).
	blockOf string
	// userFile is a file of the user's own: it is written only while it is what the plan
	// was made from, a new one is 0600, and remove deletes it.
	userFile, remove bool
}

// diff is the unified diff shown for the change, "" when there is nothing to show.
func (c change) diff(p Paths) string {
	a, b := c.old, c.data
	if c.view != nil {
		if va := c.view(a); va != nil || len(a) == 0 {
			a, b = va, c.view(b)
		} else {
			return "" // the old file cannot be read: nothing of it is shown, a note says so
		}
	}
	if c.blockOf != "" {
		return unifiedDiffShown(p.tilde(c.path), string(a), string(b), inBlocks(string(a), string(b), c.blockOf))
	}
	return unifiedDiff(p.tilde(c.path), string(a), string(b))
}

// inBlocks says whether line ai of a or line bj of b is inside the managed block of that
// file, markers included.
func inBlocks(a, b, name string) func(ai, bj int) bool {
	in := func(f rcFile, n int) bool { return f.block != nil && n >= f.block.Start && n < f.block.End }
	fa, fb := parseRC(a, name), parseRC(b, name)
	return func(ai, bj int) bool { return in(fa, ai) || in(fb, bj) }
}

// shown is the path for display; a file that may be a link also names its target.
func (c change) shown(p Paths) string {
	if c.viaLink {
		return p.linkLabel(c.path)
	}
	return p.tilde(c.path)
}

// contentChanged says the file's bytes are new or different; a mode fix alone is not.
func (c change) contentChanged() bool {
	return c.copyFrom != "" || !c.exists || !bytes.Equal(c.old, c.data)
}

func (c change) changed() bool {
	if c.copyFrom != "" {
		return true
	}
	return c.remove || !c.exists || !bytes.Equal(c.old, c.data) || c.modeFix
}

// modeOnly says only the modes of an existing file change, not its content.
func (c change) modeOnly() bool {
	return c.modeFix && c.exists && bytes.Equal(c.old, c.data)
}

// looser says path has a permission bit outside want (group or other bits for a folder).
func looser(path string, want os.FileMode) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().Perm()&^want != 0
}

type plan struct {
	changes  []change
	commands [][]string
	notes    []string // what was found and decided, printed with the plan
	state    State
	off      []string // optional features off, with the reason
	// keepNote says how long data is kept, in the summary and the dry run.
	keepNote string
	// shellBlock is the managed block install writes there, and shellHadBlock says the file
	// already held one (so the row says "updates", not "adds").
	shellBlock    string
	shellFunc     string // the function's name, the client's binary
	shellHadBlock bool
	manual        string // lines to add by hand for an unsupported shell
	manualTo      string // where they go
	// appManual are the lines for the user's settings file, which install could not edit.
	appManual, appManualTo string
	// recordApp writes when recording app sessions was turned on or off; nil when the
	// client has no app. It runs once the user's settings file is written.
	recordApp func() error
	paths     Paths // for the manual start command
	service   bool
	// unservice is the service install made earlier, taken away by --no-service (spec 053
	// #13); nil when there is none or its file is already gone.
	unservice *serviceRemoval
	// restart is what changed of what the service reads: the unit (reloaded, spec 024 AC1)
	// and the binary or config content (restarted). Settings and shell never count.
	restart restartWhy
	// stopWaitS is the longest stop limit of the old and the new service file: the loaded
	// job still runs under the old one, and the old file is overwritten before Start.
	stopWaitS int
	// moveAside is where the unreadable state file is moved before the state is rebuilt
	// (spec 052 AC11); rebuild says there is no state to tell which files are install's.
	moveAside string
	rebuild   bool
	// upgrade brings the store of an older gateway to this version, before the files are
	// written (spec 079); nil when there is nothing to do.
	upgrade *storeUpgrade
}

// Install runs `gateway install` and returns its exit code.
func Install(e *Env, c Client, o InstallOptions) int {
	// install.sh prints its own banner and says so; one banner per run (spec 053 D2).
	if e.Getenv == nil || e.Getenv("LLM_GATEWAY_FROM_INSTALL_SH") != "1" {
		e.banner()
	}
	// Questions need somewhere to be answered; with nowhere, stop before looking at
	// anything instead of answering for the user (spec 053 AC32).
	if !o.Yes && !o.Check && !o.DryRun && e.answers() == nil {
		e.hang("", "No terminal to answer questions on: run again with --yes to install without questions, or with --check or --dry-run to look first.")
		return ExitStopped
	}
	pre := runPreflight(e, c, checkOpts{noService: o.NoService})
	pre.render()
	if o.Check {
		if _, err := readState(pre.Paths.State); err != nil {
			e.hang("", brokenNote(pre.Paths, err, brokenAside(e, pre.Paths.State)))
		}
		return checkVerdict(e, pre)
	}
	if !o.DryRun {
		if !pre.offers(o.InstallDeps, o.Yes) && !o.NoService && onlyServiceMissing(pre) {
			e.hang("", noServiceHelp(e))
			if o.Yes || e.ask("Continue without the service (--no-service)? The gateway won't start at login.", false) {
				o.NoService = true
				pre.opts.noService = true
				pre.recheck("service-manager")
			}
		}
	}
	if missing := pre.MissingRequired(); len(missing) > 0 {
		pre.printManual(append(slices.Clone(pre.manual), missing...), nil)
		what, _ := blockers(missing, pre.PkgMgr, e.Root)
		e.hang("", "Stopped: "+what+". Nothing was written.")
		return ExitStopped
	}

	p := pre.Paths
	prev, stateErr := readState(p.State)
	aside := ""
	if stateErr != nil {
		// Move the broken file aside and rebuild, as for a fresh install (spec 052 AC11).
		aside = brokenAside(e, p.State)
		prev = nil
	}
	if o.DryRun {
		e.printf("Dry run: nothing is written or run.\n")
	}
	keep := chooseKeep(e, p, o)
	app := chooseApp(e, c, p, prev, o)
	pl, cfg, err := buildPlan(e, c, pre, prev, o, keep, app, aside, stateErr)
	if err != nil {
		e.hang("", fmt.Sprintf("Stopped: %v. Nothing was written.", err))
		return ExitStopped
	}
	if o.DryRun {
		printDryRun(e, p, pl)
		// The hand-start command the real run prints (spec 053 #14); the lines to add are
		// already under "== lines to add".
		q := pl
		q.manual, q.appManual = "", ""
		pre.printManual(nil, &q)
		return ExitOK
	}
	printPlan(e, p, pl)
	pre.printManual(pre.manual, &pl)
	if !o.Yes && !e.ask("Proceed?", true) {
		e.printf("Stopped. Nothing was written.\n")
		return ExitStopped
	}
	// Stopping the service cuts off a session routed through the gateway; --yes still asks
	// (spec 053 E1, as uninstall).
	if sr := pl.unservice; sr != nil && len(sr.stop) > 0 && c.Routed != nil {
		if warnRouted(e, c, cfg) && !e.ask("Stop the service anyway?", false) {
			e.hang("", "Stopped. Nothing was changed. Run gateway install --no-service from a terminal outside that session.")
			return ExitStopped
		}
	}
	if err := apply(e, p, pl); err != nil {
		var old *upgradeError
		if errors.As(err, &old) {
			sayUpgradeFailed(e, old)
			return ExitStopped
		}
		e.hang("", fmt.Sprintf("Install failed: %v", err))
		var down *startError
		if errors.As(err, &down) {
			e.printf("The gateway is not running. Start it with:\n")
			e.command("    ", down.Fix)
			e.printf("then run `gateway doctor`.\n")
		}
		return ExitStopped
	}
	healthy := true
	if pl.service {
		healthy = waitHealthy(e, cfg, storeDir(p, cfg))
	}
	summary(e, c, p, pl, prev, cfg, healthy)
	if !healthy {
		return ExitStopped
	}
	return ExitOK
}

func onlyServiceMissing(pre *Preflight) bool {
	m := pre.MissingRequired()
	return len(m) == 1 && m[0].ID == "service-manager"
}

func checkVerdict(e *Env, pre *Preflight) int {
	if m := pre.MissingRequired(); len(m) > 0 {
		pre.printManual(m, nil)
		what, offered := blockers(m, pre.PkgMgr, e.Root)
		line := "Not ready: " + what + "."
		if len(offered) > 0 {
			line += " `gateway install` offers to install " + joinAnd(offered) + "."
		}
		e.hang("", line)
		return ExitStopped
	}
	e.printf("Ready to install. Nothing was installed.\n")
	return ExitOK
}

// blockers says what stops the install, in words: a busy port, the required dependencies
// missing, or both; and the missing ones install can offer to install (spec 053 F8).
func blockers(missing []Dep, pkgMgr string, root bool) (string, []string) {
	var parts, deps, offered []string
	for _, d := range missing {
		if d.ID == "ports" {
			parts = append(parts, "a port the gateway needs is busy")
			continue
		}
		deps = append(deps, d.Name)
		if d.Offer != "" || (d.Pkg != "" && pkgCommand(pkgMgr, d.Pkg, root) != "") {
			offered = append(offered, d.Name)
		}
	}
	switch len(deps) {
	case 0:
	case 1:
		parts = append(parts, "a required dependency is missing ("+deps[0]+")")
	default:
		parts = append(parts, "required dependencies are missing ("+strings.Join(deps, ", ")+")")
	}
	return joinAnd(parts), offered
}

// defaultConfig is the config install writes when there is none: loopback only, with
// the sandbox on only when its prerequisites passed (research D6). Its addresses are the
// defaults of config.Defaults(), so they cannot drift from the loader's (research D7).
// keepDays 0 is forever: the key is there as a comment, in the form a later save switches on.
func defaultConfig(sandbox bool, dir string, keepDays int) []byte {
	d := config.Defaults()
	keep := configedit.KeepDaysLine(keepDays)
	if keepDays == 0 {
		keep = "# " + configedit.KeepDaysLine(keepSuggested)
	}
	return fmt.Appendf(nil, `# llm-gateway config, written by `+"`gateway install`"+` because there was none. It is
# yours now: install never rewrites it, except to add capture.dir when that is missing,
# and uninstall keeps it (unless --purge, which deletes the whole config folder).
# Every other key and its default is in config.example.yaml:
# https://github.com/brutally-Honest/llm-gateway/blob/main/config.example.yaml
# Loopback only: the gateway has no auth.
listen_addr: %s

ui:
  listen_addr: %s

effects:
  network:
    http_proxy_addr: %s
    socks_proxy_addr: %s
    # Claude Code's Bash sandbox, so every command's traffic reaches the proxy. true only
    # when its prerequisites were found (docs/install.md, Requirements).
    sandbox: %t

# Where captures are stored: the folder the login service uses. uninstall --purge
# deletes this folder.
# keep_days: a session with no activity for that many days is deleted for good. As a
# comment, everything is kept. `+"`gateway keep-days`"+` changes it.
capture:
  %s
  %s
`, d.ListenAddr, d.UI.ListenAddr, d.Effects.Network.HTTPProxyAddr, d.Effects.Network.SocksProxyAddr,
		sandbox, configedit.CaptureDirLine(dir), keep)
}

func buildPlan(e *Env, c Client, pre *Preflight, prev *State, o InstallOptions, keep keepChoice, app appChoice, aside string, stateErr error) (plan, config.Config, error) {
	p := pre.Paths
	pl := plan{state: State{Version: e.Version, Backups: map[string]string{}, Uncaptured: p.Uncaptured, Token: p.Token}, paths: p}
	if aside != "" {
		pl.rebuild = true
		pl.moveAside = aside
		pl.notes = append(pl.notes, brokenNote(p, stateErr, aside))
	}
	if prev != nil {
		pl.state.ConfigCreated = prev.ConfigCreated
	}

	// The binary (research D18).
	if exe, err := filepath.EvalSymlinks(e.Exe); err == nil && exe != "" {
		// The row always shows: a binary with the installed one's bytes, or the installed
		// file itself, is kept and does not restart the service (spec 053 E3).
		if _, err := os.Stat(p.Binary); err == nil && sameFile(exe, p.Binary) {
			pl.changes = append(pl.changes, change{label: "binary", path: p.Binary, exists: true})
		} else {
			pl.changes = append(pl.changes, change{label: "binary", path: p.Binary, copyFrom: exe})
		}
	}

	// The config: written only if none exists (AC12).
	sandboxOK := pre.SandboxOK()
	_, cfgExists, err := readMaybe(p.Config)
	if err != nil {
		return pl, config.Config{}, err
	}
	var cfg config.Config
	cfgDir := filepath.Dir(p.Config)
	// The folder the service will store in, never the shell's (spec 052 #3, ADR 0025).
	var dataNote string
	p.DataDir, dataNote = serviceDataDirNote(e, o.NoService)
	if dataNote != "" {
		pl.notes = append(pl.notes, dataNote)
	}
	capNote := captureNote(p, p.DataDir, shellDataDir(e))
	if capNote != "" {
		pl.notes = append(pl.notes, capNote)
	}
	if cfgExists {
		if cfg, err = e.LoadConfig(p.Config); err != nil {
			return pl, cfg, fmt.Errorf("the config %s is not valid (%w); fix it or move it away", p.tilde(p.Config), err)
		}
		old, _, _ := readMaybe(p.Config)
		pl.keepNote = keepNote(o, cfg.Capture.KeepDays, true)
		fix := looser(p.Config, 0o600) || looser(cfgDir, 0o700)
		edited := ""
		if cfg.Capture.Dir == "" && p.DataDir != "" {
			var why string
			if edited, why = captureEdit(e, p.Config, old, cfg, p.DataDir); why != "" {
				pl.notes = append(pl.notes, handEdit(p, p.DataDir, why))
			}
		}
		if edited != "" {
			pl.notes = append(pl.notes, "Config "+p.tilde(p.Config)+" exists: kept, with capture.dir added.")
			ch := fileChange(prev, "config", p.Config, []byte(edited), &pl)
			ch.private, ch.modeFix = true, fix
			pl.changes = append(pl.changes, ch)
		} else {
			// Listed as unchanged, or updated when a looser mode on the file or its folder is
			// tightened; the content is not written (tightenOnly).
			pl.changes = append(pl.changes, change{label: "config", path: p.Config, old: old, exists: true,
				data: old, private: true, modeFix: fix, tightenOnly: true})
		}
	} else {
		cfg = config.Defaults()
		cfg.Effects.Network.Sandbox = sandboxOK
		cfg.Capture.Dir = p.DataDir
		cfg.Capture.KeepDays = keep.days
		pl.keepNote = keepNote(o, keep.days, false)
		pl.changes = append(pl.changes, change{label: "config", path: p.Config, data: defaultConfig(sandboxOK, p.DataDir, keep.days), private: true})
		pl.state.ConfigCreated = true
	}
	// The same rule the gateway starts with (spec 022), before anything is written.
	if e := config.CheckListeners(cfg); e != nil {
		return pl, cfg, fmt.Errorf("the config %s is not valid (%s); fix it or move it away", p.tilde(p.Config), e.Message())
	}

	// The client's settings file (AC13, research D5).
	sandbox := cfg.Effects.Network.Sandbox && sandboxOK
	if !sandboxOK {
		// The cause is in Preflight and the fix under Do by hand; it is not said again here.
		pl.off = append(pl.off, "network effects, sandbox part: off; only programs that honour HTTPS_PROXY are seen")
	} else if !cfg.Effects.Network.Sandbox {
		pl.off = append(pl.off, "network effects, sandbox part: effects.network.sandbox is false in your config")
	}
	if why, fix := sandboxConflict(e, c, p, cfg); why != "" {
		pl.notes = append(pl.notes, "Warning: "+why+". To fix it, "+fix+".")
	}
	settings := c.Settings(cfg, sandbox)
	pl.changes = append(pl.changes, settingsChange(c, prev, p, settings, &pl))
	pl.state.Files = append(pl.state.Files, p.Settings)

	// The service (AC14, AC16).
	if !o.NoService {
		svc := e.service()
		file := svc.File(p)
		p.StopTimeoutS = stopLimitS(cfg.ShutdownTimeout)
		pl.stopWaitS = p.StopTimeoutS
		if old, ok := readStopLimit(svc, p); ok {
			pl.stopWaitS = max(old, p.StopTimeoutS)
		}
		ch := fileChange(prev, "service", file, svc.Render(p), &pl)
		var prior *PriorService
		if prev != nil && prev.Service != nil {
			prior = prev.Service.Prior // kept across upgrades: it is the state before the first install
		}
		if ch.exists && ch.changed() && !managedFile(prev, file, ch.old) {
			// What the user's own service was doing, so uninstall can put it back (D25).
			st := svc.Status(p)
			prior = &PriorService{Enabled: st.AtLogin, Running: st.Running}
			pl.notes = append(pl.notes, fmt.Sprintf("Found a %s service file not made by install: %s (%s)",
				svc.Kind(), p.tilde(file), priorWords(*prior)))
			if !confirmReplace(e, o, p, file, string(ch.old)) {
				pl.notes = append(pl.notes, "Kept your service file; no service was set up by install.")
				delete(pl.state.Backups, file)
				o.NoService = true
			}
		}
		if !o.NoService {
			pl.changes = append(pl.changes, ch)
			pl.restart = restartWhy{unit: ch.changed()}
			for _, c := range pl.changes {
				if c.label == "binary" || c.label == "config" {
					pl.restart.inputs = pl.restart.inputs || c.contentChanged()
				}
			}
			pl.commands = append(pl.commands, svc.StartCommands(p, pl.restart)...)
			pl.state.Files = append(pl.state.Files, file)
			pl.state.Service = &ServiceState{Kind: svc.Kind(), File: file, Prior: prior}
			pl.service = true
		}
	}
	if err := planUpgrade(e, c, p, cfg, &pl); err != nil {
		return pl, cfg, err
	}
	if o.NoService {
		pl.off = append(pl.off, "start at login: --no-service")
		// The service install made is stopped and removed, not left running and unlisted
		// (spec 053 #13, ADR 0027). The state drops it either way.
		if prev != nil && prev.Service != nil {
			svc := e.service()
			if file := svc.File(p); file != "" {
				if data, ok, _ := readMaybe(file); ok && (prev.owns(file) || bytes.Contains(data, []byte(managedMark))) {
					sr := planServiceRemoval(svc, p, prev, file)
					pl.unservice = &sr
				}
			}
		}
	}

	// The shell (AC15, AC16).
	api := "http://" + cfg.ListenAddr
	block := shellBlock(e, c, p, api)
	sh, rc := shellRC(e)
	switch {
	case o.NoShell:
		// Approval point 8: the block is still printed, under Do by hand, to paste.
		pl.manual, pl.manualTo = block, manualRC(sh)
		if rc != "" {
			pl.manualTo = p.tilde(rc)
		}
		pl.off = append(pl.off, "claude function: --no-shell; the lines to add are under Do by hand")
	case rc == "":
		pl.manual, pl.manualTo = block, manualRC(sh)
		pl.off = append(pl.off, "claude function: "+orUnknown(sh)+" is not zsh or bash")
	default:
		if err := shellChange(e, c, o, p, prev, rc, block, &pl); err != nil {
			return pl, cfg, err
		}
	}
	for _, other := range otherRCs(e, rc) {
		if f := readRC(other, c.Binary); len(f.defs) > 0 {
			pl.notes = append(pl.notes, "Also found a "+c.Binary+" function in "+p.tilde(other)+" (another shell's file): left as it is.")
		}
	}

	if !pre.found("git") {
		pl.off = append(pl.off, "file diffs from git: git not found (diffs only from stored copies of small text files)")
	}
	if !pre.found("docker") {
		pl.off = append(pl.off, "observability stack: Docker not found")
	}

	planApp(e, c, p, prev, o, app, cfg, &pl)

	if prev != nil {
		for k, v := range prev.Backups {
			if o.NoService && prev.Service != nil && k == prev.Service.File {
				continue // the service is gone and the user's own file is back
			}
			if _, ok := pl.state.Backups[k]; !ok {
				pl.state.Backups[k] = v
			}
		}
	}
	if len(pl.state.Backups) == 0 {
		pl.state.Backups = nil
	}
	pl.changes = append(pl.changes, change{label: "state", path: p.State, data: pl.state.encode(), private: true})
	last := &pl.changes[len(pl.changes)-1]
	if !pl.rebuild { // the broken file is moved away, so the new state replaces nothing
		last.old, last.exists, _ = readMaybe(p.State)
	}
	slices.SortStableFunc(pl.changes, func(a, b change) int {
		switch {
		case a.afterState == b.afterState:
			return 0
		case a.afterState:
			return 1
		}
		return -1
	})
	return pl, cfg, nil
}

// priorWords says what a user's own service was doing.
func priorWords(s PriorService) string {
	on := "not enabled at login"
	if s.Enabled {
		on = "enabled at login"
	}
	if s.Running {
		return on + ", running"
	}
	return on + ", not running"
}

func orUnknown(s string) string {
	if s == "" {
		return "your shell"
	}
	return s
}

func fileChange(prev *State, label, path string, data []byte, pl *plan) change {
	old, exists, _ := readMaybe(path)
	ch := change{label: label, path: path, old: old, exists: exists, data: data}
	// A file install did not write is kept as a .bak before install takes it over (AC16),
	// even when its content is already the same, so uninstall can put the user's own file
	// back instead of deleting it (AC19).
	// With no readable state (a rebuild), a file byte-identical to what install would
	// write is install's own: a copy of it would only be restored on uninstall.
	if exists && !managedFile(prev, path, old) && (!pl.rebuild || !bytes.Equal(old, data)) {
		ch.backup = true
	}
	if ch.backup {
		pl.state.Backups[path] = backupPath(path)
	} else if b := prev.backup(path); b != "" {
		pl.state.Backups[path] = b
	}
	return ch
}

// settingsChange is the client's settings file. An existing file is merged with want, so
// the keys install does not own stay; one that cannot be merged is replaced, with a .bak
// kept and a note.
func settingsChange(c Client, prev *State, p Paths, want []byte, pl *plan) change {
	old, exists, _ := readMaybe(p.Settings)
	if !exists || c.MergeSettings == nil {
		return withView(c, fileChange(prev, "settings", p.Settings, want, pl))
	}
	merged, reordered, err := c.MergeSettings(old, want)
	if err != nil {
		ch := withView(c, fileChange(prev, "settings", p.Settings, want, pl))
		ch.backup = true
		bak := backupPath(p.Settings)
		pl.state.Backups[p.Settings] = bak
		pl.notes = append(pl.notes, fmt.Sprintf("%s is not valid JSON: replaced with install's settings; the old file is kept as %s",
			p.tilde(p.Settings), p.tilde(bak)))
		return ch
	}
	ch := withView(c, fileChange(prev, "settings", p.Settings, merged, pl))
	if ch.changed() && reordered {
		pl.notes = append(pl.notes, p.tilde(p.Settings)+": its keys were put in a stable order; nothing of yours was removed.")
	}
	return ch
}

// managedFile says install wrote path: the state lists it or it carries the mark.
func managedFile(prev *State, path string, data []byte) bool {
	return prev.owns(path) || bytes.Contains(data, []byte(managedMark))
}

func confirmReplace(e *Env, o InstallOptions, p Paths, path, old string) bool {
	e.printf("\n")
	e.hang("", fmt.Sprintf("Found in %s, not made by install:", p.tilde(path)))
	e.code("  │ ", old)
	if o.DryRun {
		e.hang("", "A real run asks before replacing it, keeping a .bak.")
		return true
	}
	if o.Yes {
		e.hang("", "Replacing it (--yes); a .bak copy is kept.")
		return true
	}
	return e.ask("Replace it with the managed version (a .bak copy is kept)?", false)
}

func readRC(path, name string) rcFile {
	data, _, _ := readMaybe(path)
	return parseRC(string(data), name)
}

// otherRCs are the zsh and bash startup files other than the one install edits.
func otherRCs(e *Env, rc string) []string {
	zdot := e.Getenv("ZDOTDIR")
	if zdot == "" {
		zdot = e.Home
	}
	var out []string
	for _, f := range []string{filepath.Join(zdot, ".zshrc"), filepath.Join(e.Home, ".bashrc"), filepath.Join(e.Home, ".bash_profile")} {
		if f != rc && !slices.Contains(out, f) {
			if _, err := os.Stat(f); err == nil {
				out = append(out, f)
			}
		}
	}
	return out
}

func shellChange(e *Env, c Client, o InstallOptions, p Paths, prev *State, rc, block string, pl *plan) error {
	real, dangling, err := resolveLink(rc)
	if err != nil {
		return err
	}
	// Writing to a missing target would replace the link (spec E11), and a target in a
	// read-only place (a Nix store, a read-only mount) would fail after other files were
	// written. Either way the file is left alone and the lines are printed.
	why := ""
	switch {
	case dangling:
		why = "is a link to a file that does not exist"
	case real != rc && !dirWritable(filepath.Dir(real)):
		why = "is a link into a read-only location"
	}
	if why != "" {
		// The reason is a note, shown before Proceed? and in the dry run; Off only says it is off.
		pl.notes = append(pl.notes, p.tilde(rc)+" "+why+": left alone. Fix that and run install again, or add the lines under Do by hand.")
		pl.off = append(pl.off, "claude function: off")
		pl.manual, pl.manualTo = block, "the file "+p.tilde(rc)+" points at"
		return nil
	}
	data, exists, err := readMaybe(rc)
	if err != nil {
		return err
	}
	f := parseRC(string(data), c.Binary)
	st := &ShellState{File: rc, Created: !exists}
	if prev != nil && prev.Shell != nil && prev.Shell.File == rc {
		st.Replaced, st.Created = prev.Shell.Replaced, prev.Shell.Created
	}
	// A link is never marked Created: uninstall would remove the link (spec 052 #9).
	if lst, lerr := os.Lstat(rc); pl.rebuild && exists && lerr == nil && lst.Mode().IsRegular() &&
		f.block != nil && strings.TrimSpace(f.withoutBlock("")) == "" {
		// Nothing but our block: the lost state cannot say install made the file, but a
		// file of only its block is install's, so uninstall removes it again.
		st.Created = true
	}
	replace := false
	if len(f.defs) > 0 {
		var found strings.Builder
		for _, d := range f.defs {
			found.WriteString(f.text(d))
		}
		pl.notes = append(pl.notes, fmt.Sprintf("Found a hand-written %s function in %s (line %d).", c.Binary, p.tilde(rc), f.defs[0].Start+1))
		if confirmReplace(e, o, p, rc, found.String()) {
			replace = true
		} else {
			pl.notes = append(pl.notes, "Kept your function; the managed one was not added, so there are never two.")
			pl.off = append(pl.off, "managed claude function: you kept your own in "+p.tilde(rc))
			return nil
		}
	}
	out, replaced := f.withBlock(block, replace)
	if replaced != "" {
		st.Replaced = replaced
	}
	ch := change{label: "shell", path: rc, old: data, exists: exists, data: []byte(out), backup: replace, viaLink: true, blockOf: c.Binary}
	if replace {
		pl.state.Backups[rc] = backupPath(rc)
	} else if b := prev.backup(rc); b != "" {
		pl.state.Backups[rc] = b
	}
	pl.changes = append(pl.changes, ch)
	pl.state.Shell = st
	pl.shellBlock, pl.shellHadBlock, pl.shellFunc = block, f.block != nil, c.Binary
	return nil
}

func printPlan(e *Env, p Paths, pl plan) {
	if len(pl.notes) > 0 {
		e.heading("Notes")
		for _, n := range pl.notes {
			e.para(n)
		}
		e.printf("\n")
	}
	e.heading("Plan")
	for _, ch := range pl.changes {
		mark, state := markOK, "write"
		switch {
		case ch.copyFrom != "":
			// The source path is in the dry run; here it would only move the wrapping.
			e.row(markOK, ch.label, "copy", p.tilde(ch.path))
			e.more("from this gateway binary")
			continue
		case !ch.changed():
			mark, state = markOff, "keep"
		case ch.remove:
			state = "remove"
		case ch.exists:
			state = "update"
		}
		if ch.label == "shell" && ch.changed() {
			// The block is not printed here: --dry-run shows it, and Do by hand when it
			// cannot be written (spec 053 AC38).
			e.row(mark, ch.label, state, ch.shown(p)+": "+pl.shellText())
			e.more("see the lines: gateway install --dry-run")
			if ch.backup {
				e.more("keeping a .bak of the current one")
			}
			continue
		}
		e.row(mark, ch.label, state, ch.shown(p))
		if ch.backup {
			e.more("keeping a .bak of the current one")
		}
		if ch.label == "service" && pl.service && len(pl.commands) == 0 {
			e.more("running; nothing it reads changed, so it is not restarted")
		}
		if ch.label == "settings" && ch.exists && ch.changed() {
			if d := ch.diff(p); d != "" {
				e.code("      ", d)
			}
		}
		if ch.label == appLabel && ch.changed() {
			if d := ch.diff(p); d != "" {
				e.more("only the gateway's hooks are shown; the rest of the file stays as it is")
				e.code("      ", d)
			}
		}
	}
	if u := pl.upgrade; u != nil {
		for _, cmd := range u.pause {
			e.row(markOK, "service", "run", unbreakable(strings.Join(cmd, " ")))
		}
		e.row(markOK, "store", "upgrade", p.tilde(u.dir)+": "+u.planText())
	}
	for _, cmd := range pl.commands {
		e.row(markOK, "service", "run", unbreakable(strings.Join(cmd, " ")))
	}
	if sr := pl.unservice; sr != nil {
		for _, cmd := range sr.stop {
			e.row(markOK, "service", "run", unbreakable(strings.Join(cmd, " ")))
		}
		e.row(markOK, "service", "remove", p.tilde(sr.step.path))
		if sr.step.restore != "" {
			e.more("putting back your own service file")
		}
		for _, cmd := range sr.restart {
			e.row(markOK, "service", "run", unbreakable(strings.Join(cmd, " ")))
		}
	}
	e.printf("\n")
}

// shellText says what the shell row's change is: the block is new, or it changes.
func (pl plan) shellText() string {
	if pl.shellHadBlock {
		return "updates the " + pl.shellFunc + " function"
	}
	n := strings.Count(strings.TrimSuffix(pl.shellBlock, "\n"), "\n") + 1
	return fmt.Sprintf("adds the %s function (%d lines)", pl.shellFunc, n)
}

// shellChanged says the plan edits the shell's startup file, so a new terminal is needed.
func (pl plan) shellChanged() bool {
	for _, ch := range pl.changes {
		if ch.label == "shell" && ch.changed() {
			return true
		}
	}
	return false
}

func printDryRun(e *Env, p Paths, pl plan) {
	notes := pl.notes
	if pl.keepNote != "" {
		notes = append(slices.Clone(notes), pl.keepNote)
	}
	if len(notes) > 0 {
		e.heading("Notes")
		for _, n := range notes {
			e.para(n)
		}
	}
	for _, ch := range pl.changes {
		switch {
		case ch.copyFrom != "":
			e.printf("\n== copy %s → %s\n", p.tilde(ch.copyFrom), p.tilde(ch.path))
		case ch.modeOnly():
			e.printf("\n== %s (%s): mode tightened (file 0600, folder 0700)\n", p.tilde(ch.path), ch.label)
		case !ch.changed() && ch.backup:
			e.printf("\n== %s (%s): unchanged, not made by install; a copy is kept as %s for uninstall\n",
				p.tilde(ch.path), ch.label, p.tilde(backupPath(ch.path)))
		case !ch.changed():
			e.printf("\n== %s (%s): unchanged\n", p.tilde(ch.path), ch.label)
		case ch.remove:
			e.printf("\n== %s (%s): removed; a copy is kept as %s\n", p.tilde(ch.path), ch.label, p.tilde(backupPath(ch.path)))
		case !ch.exists:
			e.printf("\n== %s (%s): new file\n", p.tilde(ch.path), ch.label)
			e.code("   ", string(ch.data))
		default:
			if ch.backup {
				e.printf("\n== %s (%s): changed; the current one is kept as %s\n", p.tilde(ch.path), ch.label, p.tilde(backupPath(ch.path)))
			} else {
				e.printf("\n== %s (%s): changed\n", ch.shown(p), ch.label)
			}
			if d := ch.diff(p); d != "" {
				e.code("", d)
			}
		}
	}
	cmds := slices.Clone(pl.commands)
	if u := pl.upgrade; u != nil {
		e.printf("\n== %s (store): upgraded, with the service stopped\n", p.tilde(u.dir))
		e.indented(u.planText())
		cmds = append(slices.Clone(u.pause), cmds...)
	}
	if sr := pl.unservice; sr != nil {
		cmds = append(append(cmds, sr.stop...), sr.restart...)
		if sr.step.restore != "" {
			e.printf("\n== %s (service): removed; your own file is put back from %s\n", p.tilde(sr.step.path), p.tilde(sr.step.restore))
		} else {
			e.printf("\n== %s (service): removed\n", p.tilde(sr.step.path))
		}
	}
	if len(cmds) > 0 {
		e.printf("\n== commands\n")
		for _, cmd := range cmds {
			e.command("   ", strings.Join(cmd, " "))
		}
	}
	if pl.manual != "" {
		e.printf("\n== lines to add to %s\n", pl.manualTo)
		e.code("   ", pl.manual)
	}
	if pl.appManual != "" {
		e.printf("\n== lines to add to %s\n", pl.appManualTo)
		e.code("   ", pl.appManual)
	}
	e.printf("\n")
}

func apply(e *Env, p Paths, pl plan) error {
	// Before anything is written: a file of the user's that changed since the plan stops all.
	for _, ch := range pl.changes {
		if ch.userFile && ch.changed() {
			if err := unchangedSince(ch.path, ch.old, ch.exists); err != nil {
				return fmt.Errorf("%w; nothing was written, run gateway install again", err)
			}
		}
	}
	if pl.moveAside != "" {
		if err := os.Rename(p.State, pl.moveAside); err != nil {
			return fmt.Errorf("moving %s aside: %w", p.State, err)
		}
		_ = chmod(pl.moveAside, 0o600)
	}
	if sr := pl.unservice; sr != nil {
		runStop(e, sr.stop)
		var failed []string
		if err := doRemoval(sr.step); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", p.tilde(sr.step.path), err))
		}
		_ = restoreUsersService(e, p, e.service(), true, sr.restart, sr.prior, &failed)
		if len(failed) > 0 {
			return fmt.Errorf("removing the service: %s", strings.Join(failed, "; "))
		}
	}
	if pl.upgrade != nil {
		p.StopTimeoutS = pl.stopWaitS
		ctx, done := e.upgradeSignals()
		defer done()
		if err := runUpgrade(ctx, e, p, pl.upgrade); err != nil {
			return err
		}
	}
	if err := writeFiles(e, p, pl); err != nil {
		if pl.upgrade != nil {
			return fmt.Errorf("%w. The store is upgraded, so the gateway from before cannot open it, and the service is stopped: run gateway install again", err)
		}
		return err
	}
	if pl.service {
		p.StopTimeoutS = pl.stopWaitS
		return e.service().Start(p, pl.restart)
	}
	return nil
}

// writeFiles writes what the plan changes.
func writeFiles(e *Env, p Paths, pl plan) error {
	for _, ch := range pl.changes {
		if !ch.changed() && !ch.backup {
			continue
		}
		if ch.backup && ch.exists {
			b := pl.state.Backups[ch.path]
			if b == "" {
				b = backupPath(ch.path)
			}
			if err := writeAtomic(b, ch.old, 0o600); err != nil {
				return fmt.Errorf("backing up %s: %w", ch.path, err)
			}
		}
		if !ch.changed() {
			continue // taken over as it is: only its copy was written
		}
		if ch.tightenOnly {
			tighten(e, p, ch.path)
			continue
		}
		var err error
		switch {
		case ch.userFile:
			if err = unchangedSince(ch.path, ch.old, ch.exists); err == nil {
				err = writeUserFile(ch.path, ch.data, ch.remove)
			}
		case ch.copyFrom != "":
			err = copyAtomic(ch.copyFrom, ch.path)
		case ch.private:
			err = writePrivate(ch.path, ch.data)
		case ch.viaLink:
			err = writeThrough(ch.path, ch.data, 0o644)
		default:
			err = writeAtomic(ch.path, ch.data, 0o644)
		}
		if err != nil {
			return fmt.Errorf("writing %s: %w", ch.path, err)
		}
	}
	if pl.recordApp != nil {
		if err := pl.recordApp(); err != nil {
			return fmt.Errorf("recording when app sessions are recorded: %w", err)
		}
	}
	return nil
}

// chmod is os.Chmod; a package variable so a test can make it fail without root.
var chmod = os.Chmod

// tighten chmods an existing config's folder to 0700 and the config to 0600 when either is
// looser. It never writes content: a symlinked config keeps its link and its target gets
// the mode. A chmod that fails (say, a symlink to a file another user owns) only prints a
// warning: the install itself is not stopped by it.
func tighten(e *Env, p Paths, path string) {
	dir := filepath.Dir(path)
	if looser(dir, 0o700) {
		if err := chmod(dir, 0o700); err != nil {
			e.hang("  ", fmt.Sprintf("warning: could not make %s private (%v); run: chmod 700 %s", p.tilde(dir), err, p.tilde(dir)))
		}
	}
	if looser(path, 0o600) {
		if err := chmod(path, 0o600); err != nil {
			e.hang("  ", fmt.Sprintf("warning: could not make %s private (%v); run: chmod 600 %s", p.tilde(path), err, p.tilde(path)))
		}
	}
}

// writePrivate writes path 0600 in a 0700 folder. The folder is made or tightened first,
// so the temp file is never in a looser one; only the folder itself is chmod'ed, not its
// parents.
func writePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if looser(dir, 0o700) {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	if err := writeAtomic(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600) // writeAtomic keeps an existing mode; this one is forced
}

func waitHealthy(e *Env, cfg config.Config, dir string) bool {
	url := "http://" + cfg.ListenAddr + "/healthz"
	stop := e.spin("Waiting for the gateway on " + cfg.ListenAddr)
	deadline := e.HealthWait
	if deadline == 0 {
		deadline = 30 * time.Second
	}
	const step = 500 * time.Millisecond
	ok := false
	for waited := time.Duration(0); waited <= deadline; waited += step {
		// A start that upgrades the store or makes its file smaller answers when that is done.
		for store.Upgrading(dir) {
			e.Sleep(step)
		}
		if code, err := e.HTTPStatus(url); err == nil && code == 200 {
			ok = true
			break
		}
		e.Sleep(step)
	}
	stop() // the spinner is gone before anything else prints
	if ok {
		e.printf("%s Gateway answers on %s\n\n", e.mark(markOK), cfg.ListenAddr)
	} else {
		e.printf("%s Gateway did not answer on %s\n\n", e.mark(markTodo), cfg.ListenAddr)
	}
	return ok
}

// spinnerFrames are the braille dots of the wait line.
var spinnerFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// spin shows a spinner and msg on one line, rewritten in place, until the returned stop
// is called; stop waits for the line to be cleared. With the style off it prints nothing.
func (e *Env) spin(msg string) (stop func()) {
	if !e.Style {
		return func() {}
	}
	frame := func(i int) { e.printf("\r\x1b[K%s %s", string(spinnerFrames[i%len(spinnerFrames)]), msg) }
	frame(0) // the first frame is written before the caller goes on
	quit := make(chan struct{})
	done := logging.Go(zap.NewNop(), "install-spinner", func() error {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		for i := 1; ; i++ {
			select {
			case <-quit:
				return nil
			case <-t.C:
				frame(i)
			}
		}
	})
	return func() {
		close(quit)
		<-done
		e.printf("\r\x1b[K")
	}
}

// versionText is the Summary's Version row: the version on a fresh install, "(unchanged)"
// when the previous install had this version, and "(was …)" with the version it replaces
// ("unknown" when the state recorded none).
func versionText(prev *State, now string) string {
	now = ShownVersion(now)
	switch {
	case prev == nil:
		return now
	case ShownVersion(prev.Version) == now:
		return now + " (unchanged)"
	case prev.Version == "":
		return now + " (was unknown)"
	default:
		return now + " (was " + ShownVersion(prev.Version) + ")"
	}
}

// ShownVersion is a version as every line shows it: with no leading v, as install.sh
// prints it (spec 053 F2, F10). A release tag v1.2.3 and its build 1.2.3 are the same
// version. What is compared (install-state.json, the UI cache's build identity) keeps
// the raw build string.
func ShownVersion(v string) string { return strings.TrimPrefix(v, "v") }

func summary(e *Env, c Client, p Paths, pl plan, prev *State, cfg config.Config, healthy bool) {
	svc := e.service()
	e.heading("Changes")
	for _, ch := range pl.changes {
		mark, what := markOK, "unchanged"
		switch {
		case ch.copyFrom != "":
			what = "copied"
		case !ch.exists:
			what = "new"
		case ch.remove:
			what = "removed"
		case ch.changed():
			what = "updated"
		default:
			mark = markOff
		}
		e.row(mark, ch.label, what, ch.shown(p))
		if ch.backup {
			e.more("original kept as " + p.tilde(pl.state.Backups[ch.path]))
		}
		if ch.label == "service" {
			e.more(svc.Kind() + ", starts at login")
			if healthy { // an unhealthy install names the log once, in its closing line
				e.command(strings.Repeat(" ", detailCol), "log: "+svc.LogHint(p))
			}
		}
	}
	if sr := pl.unservice; sr != nil {
		e.row(markOK, "service", "removed", p.tilde(sr.step.path))
		if sr.step.restore != "" {
			e.more("your own service file is back")
		}
	}
	var notes []string
	if pl.keepNote != "" {
		notes = append(notes, pl.keepNote)
	}
	if pl.service {
		notes = append(notes, svc.Notes()...)
	}
	if c.NetworkNote != "" && config.ProxiesServed(cfg) {
		notes = append(notes, c.NetworkNote)
	}
	if len(notes) > 0 {
		e.printf("\n")
		e.heading("Notes")
		for _, n := range notes {
			e.aside(2, markOff, n)
		}
	}
	if len(pl.off) > 0 {
		e.printf("\n")
		e.heading("Off")
		for _, o := range pl.off {
			e.aside(2, markOff, o)
		}
	}
	e.printf("\n")
	if healthy {
		closing(e, c, pl, prev, cfg)
		return
	}
	e.hang("", "Installed, but the gateway did not answer /healthz. See its log: "+svc.LogHint(p))
	e.printf("Then run `gateway doctor`.\n")
	if pl.shellChanged() {
		e.printf("Open a new terminal, then run %s.\n", c.Binary)
	}
}

// closing is the closing section: the version, the UI address and, when the shell file
// changed, the new-terminal line. Styled, its rows are in a box titled Installed; no copy
// line goes in it.
func closing(e *Env, c Client, pl plan, prev *State, cfg config.Config) {
	type fact struct{ name, value string }
	facts := []fact{{"Version", versionText(prev, e.Version)}}
	if config.UIServed(cfg) {
		facts = append(facts, fact{"UI", "http://" + cfg.UI.ListenAddr})
	}
	open := ""
	if pl.shellChanged() {
		open = "Open a new terminal, then run " + c.Binary + "."
	}
	if !e.Style {
		e.heading("Installed")
		for _, f := range facts {
			e.kv(f.name, f.value)
		}
		if open != "" {
			e.hang("    ", open)
		}
		return
	}
	var rows []string
	for _, f := range facts {
		rows = append(rows, pad(f.name, 9)+f.value)
	}
	if open != "" {
		rows = append(rows, open)
	}
	e.box("Installed", rows)
}

// withView limits the printed diff of the settings change to what install owns, so a key
// of the user's, which may hold a secret, is never shown.
func withView(c Client, ch change) change {
	ch.view = c.OwnedSettings
	return ch
}
