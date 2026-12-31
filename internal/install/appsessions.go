package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/recording"
)

// Recording the client's desktop app sessions (spec 076): hooks in the client's own settings
// file, the user's, which install edits only when asked to and only its own entries of.

// AppSessions is what the installer needs to set those hooks up. What the file and the
// entries look like is the client's to know.
type AppSessions struct {
	// Explain is said before Question, in plain words.
	Explain, Question string
	// File is the user's settings file, from install's environment.
	File func(e *Env) string
	// Command is what a hook runs: the installed binary, the API's base URL and the identity
	// token file.
	Command func(binary, apiURL, tokenFile string) string
	// Add puts the hooks into old (exists false: no file). made records what was made besides
	// them; it is kept in the install state and given back. Unchanged means they are there.
	Add func(old []byte, exists bool, command string, made json.RawMessage) ([]byte, json.RawMessage, error)
	// Remove takes them out again; gone says to delete the file.
	Remove func(data []byte, made json.RawMessage) (out []byte, gone bool, err error)
	// Has says data holds a hook of the gateway's.
	Has func(data []byte) bool
	// Owned is only the gateway's part of data, safe to print; nil when data cannot be read.
	Owned func(data []byte) []byte
	// Lines are what to add by hand.
	Lines func(command string) string
	// Check says why data lacks the hooks running command, or "".
	Check func(data []byte, command string) string
}

// AppState is the user's answer about recording app sessions. No AppState means they were
// never asked, which is not the same as no.
type AppState struct {
	On bool `json:"on"`
	// File is the settings file the hooks went into.
	File string `json:"file,omitempty"`
	// Made is the client's record of what else install made there.
	Made json.RawMessage `json:"made,omitempty"`
}

const appTurnOn = "gateway install --app-sessions"

// appLabel names the change to the user's settings file in the plan.
const appLabel = "app hooks"

// appChoice is what this run does about app sessions.
type appChoice struct {
	answered, on bool
	file         string // the settings file
}

// chooseApp settles the answer: a flag, else the earlier one, else the question. --yes, a
// dry run or no one to answer leaves it unanswered, and so off.
func chooseApp(e *Env, c Client, p Paths, prev *State, o InstallOptions) appChoice {
	a := c.App
	if a == nil {
		return appChoice{}
	}
	var was *AppState
	if prev != nil {
		was = prev.AppSessions
	}
	now := appChoice{file: a.File(e)}
	switch {
	case o.AppSessions || o.NoAppSessions:
		now.answered, now.on = true, o.AppSessions
	case was != nil:
		now.answered, now.on = true, was.On
		if was.File != "" {
			now.file = was.File // it stays where it was, whatever this shell says
		}
	default:
		// The hooks are there although no answer is recorded (the state was lost, or they
		// were added by hand): they were wanted.
		if data, ok, _ := readMaybe(now.file); ok && a.Has(data) {
			now.answered, now.on = true, true
			return now
		}
		if o.Yes || o.DryRun {
			return now
		}
		e.heading("Claude app sessions")
		e.para(a.Explain)
		yes, answered := e.answer(a.Question, false)
		e.printf("\n")
		now.answered, now.on = answered, yes
	}
	return now
}

// planApp adds to the plan what the answer asks for in the user's settings file.
func planApp(e *Env, c Client, p Paths, prev *State, o InstallOptions, now appChoice, cfg config.Config, pl *plan) {
	var was *AppState
	if prev != nil {
		was = prev.AppSessions
	}
	pl.state.AppSessions = was
	a := c.App
	if a == nil {
		return
	}
	if !now.answered {
		pl.off = append(pl.off, "Claude app sessions: not recorded; to record them, run "+appTurnOn)
		if o.DryRun && !o.Yes {
			pl.notes = append(pl.notes, "A real run asks: "+a.Question+" A dry run does not ask; add --app-sessions to see that plan.")
		}
		// Off is off, also when a settings file that is broken now turns out to have old hooks.
		pl.recordApp = func() error { return recordUnasked(e, p, prev, now.file) }
		return
	}
	st := &AppState{On: now.on, File: now.file}
	var made json.RawMessage
	if was != nil && was.File == now.file {
		made = was.Made
	}
	pl.state.AppSessions = st
	hooked := mayHave(a, now.file)
	pl.recordApp = func() error { return recordApp(e, p, prev, st.On, hooked, now.file, !st.On && mayHave(a, now.file)) }

	// Hooks in another file than today's are taken out of it.
	if was != nil && was.File != "" && was.File != now.file {
		removeApp(c, p, was.File, was.Made, pl)
	}
	if !now.on {
		st.File = ""
		pl.off = append(pl.off, "Claude app sessions: not recorded; to record them, run "+appTurnOn)
		// Nothing of ours there and never was: the file is not even looked into.
		if data, _, _ := readMaybe(now.file); (was != nil && (was.On || was.File != "")) || a.Has(data) {
			if !removeApp(c, p, now.file, made, pl) {
				st.File, st.Made = now.file, made // for the next run, once the file can be edited
			}
		}
		return
	}
	st.Made = made
	if p.Token == "" {
		pl.off = append(pl.off, "Claude app sessions: there is no folder for the identity token (HOME is not an absolute path)")
		return
	}
	command := a.Command(p.Binary, "http://"+cfg.ListenAddr, p.Token)
	byHand := func(why string) {
		pl.notes = append(pl.notes, p.tilde(now.file)+" "+why+": left as it is. Add the lines under Do by hand.")
		pl.appManual, pl.appManualTo = a.Lines(command), p.tilde(now.file)
	}
	old, exists, why := readUserFile(now.file)
	if why != "" {
		byHand(why)
		return
	}
	out, record, err := a.Add(old, exists, command, made)
	if err != nil {
		byHand("cannot be edited safely (" + err.Error() + ")")
		return
	}
	st.Made = record
	if a.File(e) != filepath.Join(e.Home, ".claude", "settings.json") {
		pl.notes = append(pl.notes, "App hooks go in "+p.tilde(now.file)+" (CLAUDE_CONFIG_DIR). The desktop app reads it only if it has the same CLAUDE_CONFIG_DIR.")
	}
	ch := change{label: appLabel, path: now.file, old: old, exists: exists, data: out, userFile: true, viaLink: true, view: a.Owned, afterState: true}
	ch.backup = exists && !bytes.Equal(old, out)
	if ch.backup {
		pl.state.Backups[ch.path] = backupPath(ch.path)
	}
	pl.changes = append(pl.changes, ch)
}

// recordApp records the answer beside the identity token once the user's settings file is
// written: when recording was turned on, or off. hooked says that the hooks were in the file
// before this install, or may have been; left that they could not be taken out. With an answer
// of yes too, recording was on already, and the time stays. Off is recorded whatever was there
// before: an uninstall leaves no record, and to the gateway none means that the hooks decide.
func recordApp(e *Env, p Paths, prev *State, on, hooked bool, file string, left bool) error {
	if p.Token == "" {
		return nil
	}
	path := filepath.Join(filepath.Dir(p.Token), recordingName)
	was, err := recording.Read(path)
	if was == nil && err == nil && prev != nil && prev.Token != "" {
		was, err = recording.Read(filepath.Join(filepath.Dir(prev.Token), recordingName)) // the state folder moved
	}
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	next := recording.Record{On: on, Since: now(), File: file, Left: left}
	switch {
	case on && hooked && was == nil && err == nil:
		return nil // since when is not known: added by hand, or by an install from before the record
	case was != nil && was.On == on && (hooked || !on):
		next.Since = was.Since
	}
	return recording.Write(path, next)
}

// recordUnasked records off for an install that was not asked. When nothing is recorded yet, a state
// folder that cannot be written only gives a warning: the user asked for nothing here.
func recordUnasked(e *Env, p Paths, prev *State, file string) error {
	err := recordApp(e, p, prev, false, false, file, namesHook(file))
	if err == nil {
		return nil
	}
	if was, rerr := recording.Read(filepath.Join(filepath.Dir(p.Token), recordingName)); was != nil || rerr != nil {
		return err
	}
	e.hang("  ", fmt.Sprintf("warning: could not record that app sessions are off (%v); if old hooks are left in %s, they are still recorded", err, p.tilde(file)))
	return nil
}

// namesHook says that the settings file has the text of the gateway's hooks, or cannot be opened, so
// that it can. It is for a file that is no JSON: one without that text has only hooks added later.
func namesHook(file string) bool {
	data, _, err := readMaybe(file)
	return err != nil || bytes.Contains(data, []byte("app-hook"))
}

// mayHave says that the user's settings file has the gateway's hooks, or cannot be read as settings,
// so that it can have them.
func mayHave(a *AppSessions, file string) bool {
	data, exists, err := readMaybe(file)
	return err != nil || exists && (a.Has(data) || a.Owned(data) == nil)
}

// removeApp plans taking the gateway's hooks out of file, when it has any. It is false when the
// file cannot be edited now.
func removeApp(c Client, p Paths, file string, made json.RawMessage, pl *plan) bool {
	old, exists, why := readUserFile(file)
	if !exists && why == "" {
		return true
	}
	var out []byte
	gone := false
	var err error
	if why == "" {
		if out, gone, err = c.App.Remove(old, made); err != nil {
			why = "cannot be edited safely (" + err.Error() + ")"
		}
	}
	if why != "" {
		pl.notes = append(pl.notes, p.tilde(file)+" "+why+": left as it is. If it has hooks that run `gateway app-hook`, remove them by hand.")
		return false
	}
	if gone && pathIsLink(file) {
		gone, out = false, []byte("{}\n") // deleting would take the user's link
	}
	if !gone && bytes.Equal(old, out) {
		return true
	}
	pl.state.Backups[file] = backupPath(file)
	pl.changes = append(pl.changes, change{label: appLabel, path: file, old: old, exists: true, data: out,
		remove: gone, backup: true, userFile: true, viaLink: true, view: c.App.Owned})
	return true
}

// readUserFile reads a file of the user's that may be a link. why says it cannot be edited:
// a link to nothing or into a folder that cannot be written, or no readable file.
func readUserFile(path string) (data []byte, exists bool, why string) {
	real, dangling, err := resolveLink(path)
	switch {
	case err != nil:
		return nil, false, "cannot be read"
	case dangling:
		return nil, false, "is a link to a file that does not exist"
	case real != path && !dirWritable(filepath.Dir(real)):
		return nil, true, "is a link into a read-only location"
	}
	if st, err := os.Stat(path); err == nil && !st.Mode().IsRegular() {
		return nil, true, "is not a regular file"
	}
	data, exists, err = readMaybe(path)
	if err != nil {
		return nil, true, "cannot be read"
	}
	return data, exists, ""
}

// unchangedSince says the user's file still is what the plan was made from.
func unchangedSince(path string, old []byte, exists bool) error {
	data, there, err := readMaybe(path)
	if err == nil && there == exists && bytes.Equal(data, old) {
		return nil
	}
	return fmt.Errorf("%s changed since the plan was made", path)
}

// writeUserFile writes the user's file in one step, through a link, keeping its mode (a new
// file is 0600), or removes it.
func writeUserFile(path string, data []byte, remove bool) error {
	if remove {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeThrough(path, data, 0o600)
}

// appChecks are doctor's two lines about app sessions.
func appChecks(e *Env, c Client, p Paths, st *State, cfg config.Config, cfgOK bool) []Result {
	var out []Result
	if a := c.App; a != nil {
		r := Result{ID: "app-sessions", Name: "Claude app sessions", Link: anchor("app-sessions")}
		file, on, answered := a.File(e), false, false
		if st != nil && st.AppSessions != nil {
			answered, on = true, st.AppSessions.On
			if st.AppSessions.File != "" {
				file = st.AppSessions.File
			}
		}
		data, exists, why := readUserFile(file)
		if !answered && exists && why == "" && a.Has(data) {
			on = true
		}
		const fix = "run gateway install"
		switch {
		case !on && answered && st.AppSessions.File != "" && (why != "" || a.Has(data)):
			r.Level, r.Detail, r.Fix = Warn, "off, but its hooks are still in "+p.tilde(file), "run gateway install --no-app-sessions"
		case !on:
			r.Level, r.Detail = Pass, "not recorded (off); to record them: "+appTurnOn
		case !cfgOK:
			r.Level, r.Detail, r.Fix = Warn, "not checked: the config does not load", "fix the config, then run gateway doctor again"
		case why != "":
			r.Level, r.Detail, r.Fix = Fail, p.tilde(file)+" "+why, "fix the file, then run gateway install"
		case !exists:
			r.Level, r.Detail, r.Fix = Fail, p.tilde(file)+" not found", fix
		default:
			command := a.Command(p.Binary, "http://"+cfg.ListenAddr, p.Token)
			if why := a.Check(data, command); why != "" {
				r.Level, r.Detail, r.Fix = Fail, p.tilde(file)+": "+why, fix+" (if the file is not valid JSON, fix it first)"
			} else if info, err := os.Stat(p.Binary); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
				r.Level, r.Detail, r.Fix = Fail, "the hooks run "+p.tilde(p.Binary)+", which is not there", fix
			} else {
				r.Level, r.Detail = Pass, "hooks in "+p.tilde(file)+" run "+p.tilde(p.Binary)
			}
		}
		out = append(out, r)
	}
	if c.AppVersions != nil {
		dir := cfg.Capture.Dir
		if dir == "" {
			dir = p.DataDir
		}
		seen, tested := c.AppVersions(dir)
		r := Result{ID: "app-version", Name: "App session version", Level: Pass, Link: anchor("app-version")}
		if seen == "" {
			r.Detail = "none seen yet in an app session; last tested: " + tested
		} else {
			r.Detail = c.Name + " " + seen + " was seen last in an app session; last tested: " + tested
		}
		out = append(out, r)
	}
	return out
}
