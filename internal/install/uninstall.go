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

	"github.com/brutally-honest/llm-gateway/internal/config"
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
	viaLink bool // the file may be the user's symlink: written through it, never removed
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
	u.target = p.tilde(p.ConfigDir)
	if u.delData {
		u.target += " and " + p.tilde(p.DataDir)
	}
	u.svc = e.service()
	return 0, false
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
		u.stop = svc.StopCommands(p)
		r := removal{label: "service", path: file, remove: true, restore: existingBackup(st, file)}
		// The user's own service goes back to how install found it (D25).
		if r.restore != "" && st != nil && st.Service != nil && st.Service.Prior != nil {
			u.prior = st.Service.Prior
			u.restart = svc.RestoreCommands(p, u.prior.Enabled, u.prior.Running)
		}
		u.steps = append(u.steps, r)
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
	r := removal{label: "shell", path: rc, rewrite: []byte(out), viaLink: true}
	// A file install created and the user has since linked is emptied, not
	// removed: removing it would delete the link and leave the block in the target.
	if st != nil && st.Shell != nil && st.Shell.Created && strings.TrimSpace(out) == "" && !pathIsLink(rc) {
		r = removal{label: "shell", path: rc, remove: true}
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

// planKeep lists what uninstall leaves in place.
func (u *uninstaller) planKeep() {
	e, c, o, p := u.e, u.c, u.o, u.p
	u.keep = append(u.keep, p.tilde(p.Binary)+" (the gateway binary; remove it last with `rm "+p.tilde(p.Binary)+"`)")
	if !o.Purge {
		u.keep = append(u.keep, p.tilde(p.Config)+" (your config)", p.tilde(p.DataDir)+" (captured data, "+humanBytes(dirSize(p.DataDir))+")")
	} else {
		if u.keepWhy != "" {
			u.keep = append(u.keep, p.tilde(p.DataDir)+" ("+u.keepWhy+")")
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
	e.printf("Uninstall\n  Will remove\n")
	for _, cmd := range u.stop {
		e.command(row("run"), strings.Join(cmd, " ")) // a command to copy: never wrapped
	}
	for _, s := range u.steps {
		switch {
		case s.rewrite != nil:
			old, _, _ := readMaybe(s.path)
			e.hang(row(s.label), "the marker block from "+p.linkLabel(s.path))
			if d := unifiedDiff(p.tilde(s.path), string(old), string(s.rewrite)); d != "" {
				e.code("        ", d)
			}
		default:
			e.hang(row(s.label), p.tilde(s.path))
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
	e.printf("  Will keep\n")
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
		if why := c.Routed(e.Getenv, uninstallConfig(e, u.p)); why != "" {
			e.printf("\n")
			e.hang("", fmt.Sprintf("Warning: this command runs in a session routed through this gateway (%s).", why))
			e.hang("", "Stopping the service cuts that session off: its model calls fail until the gateway runs again.")
			if !e.ask("Stop the service anyway?", false) {
				e.hang("", "Stopped. Nothing was changed. Run gateway uninstall from a terminal outside that session, or pass --yes --force.")
				return ExitStopped, true
			}
		}
	}
	return 0, false
}

// askPurge asks whether to delete the config and data; it reports whether to.
func (u *uninstaller) askPurge() bool {
	e, o, p := u.e, u.o, u.p
	if !o.Purge {
		return false
	}
	var purge bool
	q := fmt.Sprintf("Delete the config in %s? This cannot be undone.", p.tilde(p.ConfigDir))
	if u.delData {
		q = fmt.Sprintf("Delete %s of captured data in %s and the config in %s? This cannot be undone.",
			humanBytes(dirSize(p.DataDir)), p.tilde(p.DataDir), p.tilde(p.ConfigDir))
	}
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
	for _, cmd := range u.stop {
		if out, err := e.Run.Output(cmd[0], cmd[1:]...); err != nil {
			e.printf("  %s: %v %s (continuing)\n", strings.Join(cmd, " "), err, strings.TrimSpace(out))
		}
	}
	var failed []string
	for _, s := range u.steps {
		if err := doRemoval(s); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", p.tilde(s.path), err))
		}
	}
	return failed
}

// restoreService reloads the service manager and starts the user's own service again;
// it adds failures to failed and returns the line to print about it.
func (u *uninstaller) restoreService(failed *[]string) string {
	e, p, svc := u.e, u.p, u.svc
	if svc.Kind() == "systemd" && len(u.stop) > 0 {
		_, _ = e.Run.Output("systemctl", "--user", "daemon-reload")
	}
	var restored string
	if len(u.restart) > 0 {
		ok := true
		for _, cmd := range u.restart {
			if out, err := e.Run.Output(cmd[0], cmd[1:]...); err != nil {
				ok = false
				*failed = append(*failed, fmt.Sprintf("%s: %v %s", strings.Join(cmd, " "), err, strings.TrimSpace(out)))
			}
		}
		if ok {
			restored = fmt.Sprintf("Your own service file is back as it was before install (%s).\n  To stop it: %s\n",
				priorWords(*u.prior), svc.StopHint(p))
		}
	} else if u.prior != nil {
		restored = fmt.Sprintf("Your own service file is back as it was before install (%s).\n", priorWords(*u.prior))
	}
	return restored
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
			u.target = p.tilde(p.ConfigDir)
		}
	}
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
// everything else is gone: the macOS logs and the startup-error record. --purge deletes
// the config folder and the data folder the config names.
func purgeKept(e *Env, p Paths, svc ServiceManager) []string {
	var keep []string
	if svc.Kind() == "launchd" {
		if _, err := os.Stat(logDir(p)); err == nil {
			keep = append(keep, p.tilde(logDir(p))+" (the service logs)")
		}
	}
	if p.StartupError != "" {
		if _, err := os.Stat(p.StartupError); err == nil {
			keep = append(keep, p.tilde(p.StartupError)+" (the last startup error record)")
		}
	}
	if p.Uncaptured != "" {
		if _, err := os.Stat(p.Uncaptured); err == nil {
			keep = append(keep, p.tilde(p.Uncaptured)+" (the record of runs that missed the gateway)")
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
	e.printf("  Kept\n")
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
	if s.rewrite != nil {
		if s.viaLink {
			return writeThrough(s.path, s.rewrite, 0o644)
		}
		return writeAtomic(s.path, s.rewrite, 0o644)
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if s.restore != "" {
		return os.Rename(s.restore, s.path)
	}
	return nil
}
