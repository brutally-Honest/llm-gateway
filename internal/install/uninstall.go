package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/launch"
)

// UninstallOptions are `gateway uninstall`'s flags.
type UninstallOptions struct {
	Yes, Purge bool
	// Force, with Yes, also skips the question about cutting off the calling session.
	Force bool
}

type removal struct {
	label   string
	path    string
	restore string // a .bak to move back into place after the removal
	rewrite []byte // instead of removing: the file's new content (the shell file)
	remove  bool
	// old, for a file of the user's own, is what the plan was made from; bak is where it
	// is copied first, and view what of it may be printed.
	old     []byte
	bak     string
	view    func([]byte) []byte
	folder  bool // path is the launches folder: removed with the files in it
	viaLink bool // the file may be the user's symlink: written through it, never removed
	// blockLines is the marker block's length, for the shell row (spec 053 F4); putBack says
	// the function it replaced is put back.
	blockLines int
	putBack    bool
}

// uninstaller carries what the uninstall steps share: the paths, the saved state and the
// plan being built (what to stop, remove, restart and keep).
type uninstaller struct {
	e   *Env
	c   Client
	o   UninstallOptions
	p   Paths
	st  *State
	svc ServiceManager

	delData bool   // purge also deletes the data folder
	keepWhy string // why the data folder is kept under --purge
	target  string // what the purge line names

	stateDir string // the gateway's state folder: the one install recorded, else today's
	delState bool   // purge also deletes the state folder
	stateWhy string // why the state folder is kept under --purge

	steps        []removal
	stop         [][]string
	restart      [][]string
	keep         []string
	prior        *PriorService
	rc           string // the shell file holding the marker block
	purgedOwn    []string
	declinedKeep []string
	purgeNote    string
}

// Uninstall runs `gateway uninstall` and returns its exit code (spec AC19, AC20).
func Uninstall(e *Env, c Client, o UninstallOptions) int {
	u := &uninstaller{e: e, c: c, o: o, p: paths(e, c)}
	if code, stopped := u.resolve(); stopped {
		return code
	}
	u.planService()
	u.planShell()
	u.planToken()
	u.planLaunches()
	u.planRecording()
	u.planApp() // before planSettings, whose last step removes the state
	u.planSettings()
	u.planKeep()

	if len(u.steps) == 0 && !o.Purge {
		e.hang("", "Nothing to uninstall: no service, shell block or settings file made by install was found.")
		printKeep(e, u.keep)
		return ExitOK
	}

	u.printPlan()
	if code, stopped := u.confirm(); stopped {
		return code
	}
	purge := u.askPurge()

	failed := u.apply()
	restored := u.restoreService(&failed)
	u.dropShellBackup()
	u.dropAppBackup()
	if purge {
		failed = append(failed, u.purgeFolders()...)
	}
	if len(failed) > 0 {
		e.printf("Uninstall finished with errors:\n")
		for _, f := range failed {
			e.item(2, markTodo, f)
		}
		return ExitStopped
	}
	e.printf("Uninstalled.\n")
	if purge {
		e.hang("  ", fmt.Sprintf("Deleted %s%s.", u.target, u.purgeNote))
	}
	if restored != "" {
		e.indented(restored)
	}
	printKeep(e, u.keep)
	if slices.ContainsFunc(u.steps, func(s removal) bool { return s.label == "shell" }) {
		e.printf("Open a new terminal: %s then runs plain %s.\n", c.Binary, c.Name)
	}
	return ExitOK
}

// resolve reads the state, finds the data folder and checks --purge is safe; stopped
// reports that uninstall must end with code.
func (u *uninstaller) resolve() (code int, stopped bool) {
	e, o, p := u.e, u.o, &u.p
	st, err := readState(p.State)
	if err != nil {
		e.printf("Stopped: cannot read %s: %v\nNothing was changed. Install first (%s), then uninstall can run.\n", p.tilde(p.State), err, brokenFix)
		return ExitStopped, true
	}
	u.st = st
	// The data folder is the one the config names, which the service reads; else the
	// service's own default, never the shell's (spec 052 AC3, ADR 0025).
	p.DataDir = configuredDataDir(e, *p)
	if o.Purge && !safeToDelete(p.DataDir, e.Home) {
		e.printf("Stopped: --purge would delete %s, which is empty, relative, the root, or your home\n", p.DataDir)
		e.printf("folder or a parent of it (also through a link). Nothing was changed.\n")
		return ExitStopped, true
	}
	// Purge deletes that folder only when every entry in it is one the gateway makes: a
	// capture.dir pointing at a folder of other files, or at a symlink, must not take
	// them with it.
	if o.Purge {
		u.delData, u.keepWhy = purgeVerdict(p.DataDir)
	}
	// The state folder is the one install recorded for the token (spec 053 E10), else the
	// one this environment names; purge checks it as the data folder is checked.
	u.stateDir = stateFolder(*p, st)
	if o.Purge && u.stateDir != "" && !safeToDelete(u.stateDir, e.Home) {
		e.printf("Stopped: --purge would delete %s, which is empty, relative, the root, or your home\n", u.stateDir)
		e.printf("folder or a parent of it (also through a link). Nothing was changed.\n")
		return ExitStopped, true
	}
	if o.Purge {
		u.delState, u.stateWhy = stateVerdict(u.stateDir)
	}
	dirs := []string{p.ConfigDir}
	if u.delData {
		dirs = append(dirs, p.DataDir)
	}
	if u.delState {
		dirs = append(dirs, u.stateDir)
	}
	u.setTarget(dirs...)
	u.svc = e.service()
	return 0, false
}

// stateFolder is the gateway's state folder: the folder of the token file install recorded,
// else of the token file this environment names; "" when neither places one.
func stateFolder(p Paths, st *State) string {
	if st != nil && st.Token != "" {
		return filepath.Dir(st.Token)
	}
	if p.Token != "" {
		return filepath.Dir(p.Token)
	}
	return ""
}

// setTarget sets what the purge line names: the folders purge deletes, in order.
func (u *uninstaller) setTarget(dirs ...string) {
	names := make([]string, 0, len(dirs))
	for _, d := range dirs {
		names = append(names, u.p.tilde(d))
	}
	u.target = strings.Join(names, " and ")
}

// planToken queues the removal of the gateway-token file, which the gateway writes at each
// start, when it is there. A state folder that is a link is neither followed nor touched.
func (u *uninstaller) planToken() {
	if u.stateDir == "" {
		return
	}
	if fi, err := os.Lstat(u.stateDir); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return
	}
	tok := filepath.Join(u.stateDir, tokenName)
	if _, err := os.Lstat(tok); err != nil {
		return
	}
	u.steps = append(u.steps, removal{label: "token", path: tok, remove: true})
}

// planRecording queues the removal of the record of when app sessions are recorded: with the
// hooks gone, the next install starts a new one.
func (u *uninstaller) planRecording() {
	if u.stateDir == "" {
		return
	}
	if fi, err := os.Lstat(u.stateDir); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return
	}
	if rec := filepath.Join(u.stateDir, recordingName); pathExists(rec) {
		u.steps = append(u.steps, removal{label: "recording", path: rec, remove: true})
	}
}

// planLaunches queues the removal of the folder of the launches' settings files, copies of the
// settings file uninstall removes. It stays, and is named, when it holds anything else.
func (u *uninstaller) planLaunches() {
	if u.stateDir == "" {
		return
	}
	if fi, err := os.Lstat(u.stateDir); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return
	}
	dir := filepath.Join(u.stateDir, launch.DirName)
	if _, err := os.Lstat(dir); err != nil {
		return
	}
	if launchesMade(dir) {
		u.steps = append(u.steps, removal{label: "launches", path: dir, folder: true})
	} else if !u.o.Purge { // purge keeps the whole state folder then, and says so
		u.keep = append(u.keep, u.p.tilde(dir)+" (holds files the gateway did not make)")
	}
}

// planService queues the removal of the service file, only when install made it.
func (u *uninstaller) planService() {
	p, st, svc := u.p, u.st, u.svc
	file := svc.File(p)
	if file == "" {
		return
	}
	data, ok, _ := readMaybe(file)
	if !ok {
		return
	}
	if st.owns(file) || bytes.Contains(data, []byte(managedMark)) {
		sr := planServiceRemoval(svc, p, st, file)
		u.stop, u.restart, u.prior = sr.stop, sr.restart, sr.prior
		u.steps = append(u.steps, sr.step)
	} else {
		u.keep = append(u.keep, p.tilde(file)+" (a service file not made by install)")
	}
}

// planShell queues taking the marker block out of the shell file, putting back what it
// replaced (research D10).
func (u *uninstaller) planShell() {
	e, st := u.e, u.st
	replaced := ""
	if st != nil && st.Shell != nil {
		u.rc, replaced = st.Shell.File, st.Shell.Replaced
	} else if _, f := shellRC(e); f != "" {
		u.rc = f
	}
	rc := u.rc
	if rc == "" {
		return
	}
	data, ok, _ := readMaybe(rc)
	if !ok {
		return
	}
	f := parseRC(string(data), u.c.Binary)
	if f.block == nil {
		return
	}
	out := f.withoutBlock(replaced)
	n := f.block.End - f.block.Start
	r := removal{label: "shell", path: rc, rewrite: []byte(out), viaLink: true, blockLines: n, putBack: replaced != ""}
	// A file install created and the user has since linked is emptied, not
	// removed: removing it would delete the link and leave the block in the target.
	if st != nil && st.Shell != nil && st.Shell.Created && strings.TrimSpace(out) == "" && !pathIsLink(rc) {
		r = removal{label: "shell", path: rc, remove: true, blockLines: n}
	}
	u.steps = append(u.steps, r)
}

// planSettings queues removing the settings file install made, restoring the one it
// replaced, and the state file after it.
func (u *uninstaller) planSettings() {
	p, st, o := u.p, u.st, u.o
	// With --purge, a settings file inside the config or data folder is deleted with
	// it, so it is named on the purge line, not in the keep list (unless purge is declined).
	inPurge := func(path string) bool { return within(path, p.ConfigDir) || (u.delData && within(path, p.DataDir)) }
	if _, ok, _ := readMaybe(p.Settings); ok {
		if st.owns(p.Settings) {
			r := removal{label: "settings", path: p.Settings, remove: true, restore: existingBackup(st, p.Settings)}
			u.steps = append(u.steps, r)
			if r.restore != "" && o.Purge && inPurge(p.Settings) {
				u.purgedOwn = append(u.purgedOwn, "your own "+filepath.Base(p.Settings))
			}
		} else if o.Purge && inPurge(p.Settings) {
			u.purgedOwn = append(u.purgedOwn, "your own "+filepath.Base(p.Settings))
			u.declinedKeep = append(u.declinedKeep, p.tilde(p.Settings)+" (not made by install)")
		} else {
			u.keep = append(u.keep, p.tilde(p.Settings)+" (not made by install)")
		}
	}
	if len(u.purgedOwn) > 0 {
		u.purgeNote = " (including " + strings.Join(u.purgedOwn, ", ") + ")"
	}
	if st != nil {
		u.steps = append(u.steps, removal{label: "state", path: p.State, remove: true})
	}
}

// planApp queues taking the app hooks out of the user's settings file: the file the state
// recorded, else the one this environment names. With no state, only the hooks go.
func (u *uninstaller) planApp() {
	a, p, st := u.c.App, u.p, u.st
	if a == nil {
		return
	}
	files := []string{a.File(u.e)}
	var was *AppState
	if st != nil && st.AppSessions != nil {
		was = st.AppSessions
		if was.File != "" && was.File != files[0] {
			files = append(files, was.File)
		}
	}
	for _, file := range files {
		var made json.RawMessage
		if was != nil && was.File == file {
			made = was.Made
		}
		pl := plan{state: State{Backups: map[string]string{}}}
		removeApp(u.c, p, file, made, &pl)
		for _, n := range pl.notes {
			if was != nil && (was.On || was.File != "") {
				u.keep = append(u.keep, n)
			}
		}
		for _, ch := range pl.changes {
			u.steps = append(u.steps, removal{label: appLabel, path: ch.path, rewrite: ch.data, remove: ch.remove,
				old: ch.old, bak: pl.state.Backups[ch.path], view: ch.view, viaLink: true})
			u.keep = append(u.keep, p.tilde(pl.state.Backups[ch.path])+" (the copy of "+p.tilde(ch.path)+" with the app hooks)")
		}
	}
}

// dropAppBackup removes the copy install made of the user's settings file, when the file is
// byte for byte that copy again.
func (u *uninstaller) dropAppBackup() {
	st := u.st
	if st == nil || st.AppSessions == nil {
		return
	}
	file := st.AppSessions.File
	if b := st.backup(file); b != "" {
		now, ok, _ := readMaybe(file)
		if orig, there, _ := readMaybe(b); ok && there && bytes.Equal(now, orig) {
			_ = os.Remove(b)
		}
	}
}

// planKeep lists what uninstall leaves in place.
func (u *uninstaller) planKeep() {
	e, c, o, p := u.e, u.c, u.o, u.p
	u.keep = append(u.keep, p.tilde(p.Binary)+" (the gateway binary; remove it last with `rm "+p.tilde(p.Binary)+"`)")
	if !o.Purge {
		u.keep = append(u.keep, p.tilde(p.Config)+" (your config)", p.tilde(p.DataDir)+" (captured data, "+humanBytes(dirSize(p.DataDir))+")")
		u.keep = append(u.keep, u.stateKept("")...)
	} else {
		if u.keepWhy != "" {
			u.keep = append(u.keep, p.tilde(p.DataDir)+" ("+u.keepWhy+")")
		}
		if !u.delState {
			u.keep = append(u.keep, u.stateKept(u.stateWhy)...)
		} else {
			// Kept if purge is declined: the state folder then stays with its records.
			u.declinedKeep = append(u.declinedKeep, u.stateKept("")...)
		}
		u.keep = append(u.keep, purgeKept(e, p, u.svc)...)
	}
	if deps := installedDeps(e, c, p.BinDir); len(deps) > 0 {
		u.keep = append(u.keep, "dependencies found: "+strings.Join(deps, ", "))
	}
}

// printPlan shows what will be removed and what will be kept.
func (u *uninstaller) printPlan() {
	e, p := u.e, u.p
	// Every row label is padded to one width, the longest label printed (at least 7), so
	// each row's detail and each line continuing it start in the same column (item #19).
	w := 7
	for _, s := range u.steps {
		w = max(w, len(s.label))
	}
	if len(u.stop)+len(u.restart) > 0 {
		w = max(w, len("run"))
	}
	if u.o.Purge {
		w = max(w, len("purge"))
	}
	row := func(label string) string { return fmt.Sprintf("    %-*s ", w, label) }
	indent := strings.Repeat(" ", len(row("")))
	e.heading("Uninstall")
	e.printf("  %s\n", e.bold("Will remove"))
	for _, cmd := range u.stop {
		e.command(row("run"), strings.Join(cmd, " ")) // a command to copy: never wrapped
	}
	for _, s := range u.steps {
		switch s.label {
		case "shell":
			// One row, as install's: the lines are one command away, not printed (spec 053 F4).
			text := fmt.Sprintf("%s: removes the %s function (%d lines)", p.linkLabel(s.path), u.c.Binary, s.blockLines)
			if s.remove {
				text = fmt.Sprintf("%s: removes the file, which holds only the %s function (%d lines)", p.tilde(s.path), u.c.Binary, s.blockLines)
			}
			e.hang(row(s.label), text)
			if s.putBack {
				e.hang(indent, "and puts back the "+u.c.Binary+" function it replaced")
			}
			e.hangWith(indent, "see the lines: "+unbreakable("sed -n '/>>> llm-gateway/,/<<< llm-gateway/p' "+shellArg(p.tilde(s.path))), e.dim)
		default:
			e.hang(row(s.label), p.tilde(s.path))
		}
		if s.label == appLabel {
			what := "removes the gateway's hooks; the rest of the file stays as it is"
			if s.remove {
				what = "removes the file, which install made and holds only the gateway's hooks"
			}
			e.hang(indent, what)
			ch := change{path: s.path, old: s.old, data: s.rewrite, view: s.view}
			if d := ch.diff(p); d != "" {
				e.code(indent, d)
			}
		}
		if s.restore != "" {
			e.hang(indent, "and put back the original from "+p.tilde(s.restore))
			if s.label == "service" && u.prior != nil {
				e.hang(indent, "as it was before install: "+priorWords(*u.prior))
			}
		}
	}
	for _, cmd := range u.restart {
		e.command(row("run"), strings.Join(cmd, " ")) // a command to copy: never wrapped
	}
	if u.o.Purge {
		e.hang(row("purge"), u.target+u.purgeNote)
	}
	e.printf("  %s\n", e.bold("Will keep"))
	for _, k := range u.keep {
		e.item(4, markOff, k)
	}
	e.printf("\n")
}

// confirm asks to go ahead, and again when stopping the service would cut off the
// calling session; stopped reports the answer was no.
func (u *uninstaller) confirm() (code int, stopped bool) {
	e, c, o := u.e, u.c, u.o
	if !o.Yes && !e.ask("Uninstall?", false) {
		e.printf("Stopped. Nothing was changed.\n")
		return ExitStopped, true
	}
	// Stopping the gateway cuts off a client session routed through it, such as the
	// Claude Code session running this command; --yes still asks, --force does not (D27).
	if len(u.stop) > 0 && c.Routed != nil && !o.Force {
		if warnRouted(e, c, uninstallConfig(e, u.p)) {
			if !e.ask("Stop the service anyway?", false) {
				e.hang("", "Stopped. Nothing was changed. Run gateway uninstall from a terminal outside that session, or pass --yes --force.")
				return ExitStopped, true
			}
		}
	}
	return 0, false
}

// stateKept is what stays in the state folder: the folder with its reason when it is kept
// whole, else the record files that stay in it when it is not purged (spec 053 AC11, E9).
func (u *uninstaller) stateKept(why string) []string {
	p := u.p
	if u.stateDir == "" {
		return nil
	}
	if why != "" {
		return []string{p.tilde(u.stateDir) + " (" + why + ")"}
	}
	var keep []string
	if path := filepath.Join(u.stateDir, uncapturedName); pathExists(path) {
		keep = append(keep, p.tilde(path)+" (the record of runs that missed the gateway)")
	}
	if path := filepath.Join(u.stateDir, startupName); pathExists(path) {
		keep = append(keep, p.tilde(path)+" (the last startup error record)")
	}
	return keep
}

// pathExists says path can be stat'ed.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// askPurge asks whether to delete the config, the data and the state; it reports whether to.
func (u *uninstaller) askPurge() bool {
	e, o, p := u.e, u.o, u.p
	if !o.Purge {
		return false
	}
	// What goes is said first, wrapped to the line; the question is its own last line
	// (spec 053 F5).
	what := []string{"the config in " + p.tilde(p.ConfigDir)}
	if u.delData {
		what = []string{humanBytes(dirSize(p.DataDir)) + " of captured data in " + p.tilde(p.DataDir), what[0]}
	}
	if u.delState {
		what = append(what, "the state in "+p.tilde(u.stateDir))
	}
	e.hang("", "Purge deletes "+joinAnd(what)+". This cannot be undone.")
	q := "Delete it?"
	if len(what) > 1 {
		q = "Delete them?"
	}
	var purge bool
	if o.Yes {
		e.printf("%s yes (--yes)\n", q)
		purge = true
	} else {
		purge = e.ask(q, false)
	}
	if !purge {
		e.printf("Keeping the config and the data.\n")
		u.keep = append(u.keep, u.declinedKeep...)
	}
	return purge
}

// apply stops the service and carries out each removal; it returns what failed.
func (u *uninstaller) apply() []string {
	e, p := u.e, u.p
	runStop(e, u.stop)
	var failed []string
	appFailed := false
	for _, s := range u.steps {
		// The state holds what install made in the user's file; it stays until that is done.
		if s.label == "state" && appFailed {
			continue
		}
		if err := doRemoval(s); err != nil {
			appFailed = appFailed || s.label == appLabel
			failed = append(failed, fmt.Sprintf("%s: %v", p.tilde(s.path), err))
		}
	}
	return failed
}

// restoreService reloads the service manager and starts the user's own service again;
// it adds failures to failed and returns the line to print about it.
func (u *uninstaller) restoreService(failed *[]string) string {
	return restoreUsersService(u.e, u.p, u.svc, len(u.stop) > 0, u.restart, u.prior, failed)
}

// dropShellBackup removes the rc file's .bak once its lines are back, if it holds
// nothing more.
func (u *uninstaller) dropShellBackup() {
	p, st, rc := u.p, u.st, u.rc
	if st == nil || st.Shell == nil {
		return
	}
	if b := st.backup(rc); b != "" {
		now, _, _ := readMaybe(rc)
		orig, _, _ := readMaybe(b)
		if bytes.Equal(now, orig) {
			_ = os.Remove(b)
		} else if orig != nil {
			u.keep = append(u.keep, p.tilde(b)+" (the copy of "+p.tilde(rc)+" from before install; it differs from today's file, so it was kept)")
		}
	}
}

// purgeFolders deletes the config folder and, when still safe, the data folder; it
// returns what failed.
func (u *uninstaller) purgeFolders() []string {
	p := u.p
	dirs := []string{p.ConfigDir}
	if u.delData {
		// The question may have sat open for minutes: look again right before
		// deleting, so a file dropped in meanwhile is not taken with the folder.
		ok, why := purgeVerdict(p.DataDir)
		if ok && !safeToDelete(p.DataDir, u.e.Home) {
			ok, why = false, "no longer safe to delete; not deleted"
		}
		if ok {
			dirs = append(dirs, p.DataDir)
		} else {
			if why == "" {
				why = "changed while asking; not deleted"
			}
			u.keep = append(u.keep, p.tilde(p.DataDir)+" ("+why+")")
		}
	}
	if u.delState {
		// As for the data folder, looked at again just before deleting: the token file is
		// gone by now, so what is left must still be gateway files only.
		ok, why := stateVerdict(u.stateDir)
		if ok && !safeToDelete(u.stateDir, u.e.Home) {
			ok, why = false, "no longer safe to delete; not deleted"
		}
		if ok {
			dirs = append(dirs, u.stateDir)
		} else if _, err := os.Lstat(u.stateDir); err == nil {
			if why == "" {
				why = "changed while asking; not deleted"
			}
			u.keep = append(u.keep, u.stateKept(why)...)
		}
	}
	u.setTarget(dirs...)
	var failed []string
	for _, dir := range dirs {
		if err := os.RemoveAll(dir); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", p.tilde(dir), err))
		}
	}
	return failed
}

// configuredDataDir is the capture folder the config names (the value the service
// reads); with no readable config or no capture.dir, the folder the service resolves.
func configuredDataDir(e *Env, p Paths) string {
	if _, ok, _ := readMaybe(p.Config); ok && e.LoadConfig != nil {
		if cfg, err := e.LoadConfig(p.Config); err == nil && cfg.Capture.Dir != "" {
			return filepath.Clean(cfg.Capture.Dir)
		}
	}
	return p.DataDir
}

// purgeKept lists what --purge leaves behind, so the "keep" list does not imply that
// everything else is gone: the macOS logs. --purge deletes the config folder, the data
// folder the config names and the state folder (see stateKept for what stays in it).
func purgeKept(e *Env, p Paths, svc ServiceManager) []string {
	var keep []string
	if svc.Kind() == "launchd" {
		if _, err := os.Stat(logDir(p)); err == nil {
			keep = append(keep, p.tilde(logDir(p))+" (the service logs)")
		}
	}
	return keep
}

// within reports whether dir is root or lies somewhere under it, after cleaning both
// paths. A sibling that only shares a name prefix (/a/llm-gateway-2 vs /a/llm-gateway)
// is not within.
func within(dir, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(dir))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// uninstallConfig is the config the gateway runs with: the file, else the defaults.
func uninstallConfig(e *Env, p Paths) config.Config {
	if _, ok, _ := readMaybe(p.Config); ok && e.LoadConfig != nil {
		if cfg, err := e.LoadConfig(p.Config); err == nil {
			return cfg
		}
	}
	return config.Defaults()
}

func printKeep(e *Env, keep []string) {
	e.printf("  %s\n", e.bold("Kept"))
	for _, k := range keep {
		e.item(4, markOff, k)
	}
}

func existingBackup(st *State, path string) string {
	b := st.backup(path)
	if b == "" {
		return ""
	}
	if _, err := os.Stat(b); err != nil {
		return ""
	}
	return b
}

func doRemoval(s removal) error {
	if s.label == appLabel {
		if err := unchangedSince(s.path, s.old, true); err != nil {
			return fmt.Errorf("%w; run gateway uninstall again", err)
		}
		if err := writeAtomic(s.bak, s.old, 0o600); err != nil {
			return err
		}
		return writeUserFile(s.path, s.rewrite, s.remove)
	}
	if s.rewrite != nil {
		if s.viaLink {
			return writeThrough(s.path, s.rewrite, 0o644)
		}
		return writeAtomic(s.path, s.rewrite, 0o644)
	}
	if s.folder {
		// Looked at again just before deleting: a file put there since is not taken with it.
		if !launchesMade(s.path) {
			return errors.New("holds files the gateway did not make; not deleted")
		}
		return os.RemoveAll(s.path)
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if s.restore != "" {
		return os.Rename(s.restore, s.path)
	}
	return nil
}

// serviceRemoval is what taking install's service away needs: the commands that stop it,
// the file's removal (putting a user's own file back when install replaced one) and the
// commands that bring the user's own service back to how install found it (D25). Uninstall
// and `install --no-service` share it.
type serviceRemoval struct {
	stop    [][]string
	step    removal
	restart [][]string
	prior   *PriorService
}

// planServiceRemoval plans removing file, the service install made, per the saved state.
func planServiceRemoval(svc ServiceManager, p Paths, st *State, file string) serviceRemoval {
	sr := serviceRemoval{stop: svc.StopCommands(p)}
	sr.step = removal{label: "service", path: file, remove: true, restore: existingBackup(st, file)}
	if sr.step.restore != "" && st != nil && st.Service != nil && st.Service.Prior != nil {
		sr.prior = st.Service.Prior
		sr.restart = svc.RestoreCommands(p, sr.prior.Enabled, sr.prior.Running)
	}
	return sr
}

// runStop runs the stop commands; a failure is printed and the rest still runs.
func runStop(e *Env, stop [][]string) {
	for _, cmd := range stop {
		if out, err := e.Run.Output(cmd[0], cmd[1:]...); err != nil {
			e.printf("  %s: %v %s (continuing)\n", strings.Join(cmd, " "), err, strings.TrimSpace(out))
		}
	}
}

// restoreUsersService reloads the service manager (when a service was stopped) and starts
// the user's own service again; it adds failures to failed and returns the line to print.
func restoreUsersService(e *Env, p Paths, svc ServiceManager, stopped bool, restart [][]string, prior *PriorService, failed *[]string) string {
	if svc.Kind() == "systemd" && stopped {
		_, _ = e.Run.Output("systemctl", "--user", "daemon-reload")
	}
	var restored string
	if len(restart) > 0 {
		ok := true
		for _, cmd := range restart {
			if out, err := e.Run.Output(cmd[0], cmd[1:]...); err != nil {
				ok = false
				*failed = append(*failed, fmt.Sprintf("%s: %v %s", strings.Join(cmd, " "), err, strings.TrimSpace(out)))
			}
		}
		if ok {
			restored = fmt.Sprintf("Your own service file is back as it was before install (%s).\n  To stop it: %s\n",
				priorWords(*prior), svc.StopHint(p))
		}
	} else if prior != nil {
		restored = fmt.Sprintf("Your own service file is back as it was before install (%s).\n", priorWords(*prior))
	}
	return restored
}

// warnRouted prints the warning and returns true when this command runs in a session routed
// through the gateway, whose service is about to stop.
func warnRouted(e *Env, c Client, cfg config.Config) bool {
	why := c.Routed(e.Getenv, cfg)
	if why == "" {
		return false
	}
	e.printf("\n")
	e.hang("", fmt.Sprintf("Warning: this command runs in a session routed through this gateway (%s).", why))
	e.hang("", "Stopping the service cuts that session off: its model calls fail until the gateway runs again.")
	return true
}

// shellArg is a path as a shell argument: as it is when it holds only safe characters (a
// leading ~/ stays, so the shell expands it), else in single quotes.
func shellArg(path string) string {
	safe := func(r rune) bool {
		return r == '/' || r == '.' || r == '_' || r == '-' || r == '~' || r == '+' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
	}
	if strings.IndexFunc(path, func(r rune) bool { return !safe(r) }) < 0 {
		return path
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return `"$HOME"/'` + strings.ReplaceAll(rest, "'", `'\''`) + "'"
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// joinAnd joins items as a list in a sentence: "a", "a and b", "a, b and c".
func joinAnd(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}
