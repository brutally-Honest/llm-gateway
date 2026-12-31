package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/recording"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
)

// appRecording is the user's answer about app sessions, as `gateway install` recorded it beside
// the identity token. It is read each time: install changes it while the gateway runs.
type appRecording struct {
	path string // "" without a token file: nothing is known of an answer
	log  *zap.Logger

	mu     sync.Mutex
	good   *recording.Record // the last one that could be read; nil when there was none
	known  bool              // one read worked
	warned bool              // the log has said that deliveries are dropped
}

func newAppRecording(tokenFile string, log *zap.Logger) *appRecording {
	a := &appRecording{log: log}
	if tokenFile != "" {
		a.path = filepath.Join(filepath.Dir(tokenFile), recording.FileName)
	}
	return a
}

// now is whether app sessions are recorded, and since when.
func (a *appRecording) now() sessionfile.Recording {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state()
}

func (a *appRecording) state() sessionfile.Recording {
	r, ok := a.read()
	switch {
	case !ok:
		return sessionfile.Recording{Off: true} // it can be off: nothing is read until that is known
	case r == nil:
		return sessionfile.Recording{}
	}
	return sessionfile.Recording{Off: !r.On, Since: r.Since}
}

// start compares the record with the settings file: hooks that were taken out by hand mean that
// recording is off, whatever was answered.
func (a *appRecording) start() {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.read()
	if !ok || r == nil || r.File == "" {
		return
	}
	if !r.On {
		a.byHand(r)
		return
	}
	if has, known := appHooksIn(r.File); known && !has {
		a.write(recording.Record{Since: time.Now(), File: r.File})
	}
}

// byHand turns recording on when the settings file has the gateway's hooks again although it was
// turned off: the user added them since. It is false while recording stays off.
func (a *appRecording) byHand(r *recording.Record) bool {
	has, known := appHooksIn(r.File)
	switch {
	case !known, has && r.Left:
		return false
	case has:
		return a.write(recording.Record{On: true, Since: time.Now(), File: r.File})
	case r.Left: // they are gone now, so the next time they are there they were added
		a.write(recording.Record{Since: r.Since, File: r.File})
	}
	return false
}

// wanted says whether a delivery of an app session is kept, and since when they are. One that
// comes while recording is off is from hooks added by hand since, which turn it on from now, or
// from a session that still has the old ones.
func (a *appRecording) wanted() (since time.Time, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.state()
	if st.Off && a.good != nil && a.byHand(a.good) {
		st = a.state()
	}
	if st.Off && !a.warned {
		a.warned = true
		a.log.Info("hook events of app sessions are not kept: recording them is off; to turn it on: gateway install --app-sessions")
	}
	return st.Since, !st.Off
}

// read is the record, nil when there is none; ok is false when it is not known. One that cannot be
// read now is as it was before.
func (a *appRecording) read() (r *recording.Record, ok bool) {
	if a.path == "" {
		return nil, true
	}
	r, err := recording.Read(a.path)
	if err == nil {
		if r == nil && a.good != nil {
			// Uninstall took it away while this gateway runs: off until an install writes a new one.
			r = &recording.Record{}
		}
		a.good, a.known = r, true
		return r, true
	}
	if !a.known {
		if !a.warned {
			a.warned = true
			a.log.Warn("the record of when app sessions are recorded cannot be read, so they are not recorded; to fix it: gateway install --app-sessions")
		}
		return nil, false
	}
	return a.good, true
}

func (a *appRecording) write(r recording.Record) bool {
	if err := recording.Write(a.path, r); err != nil {
		// No path or error text: it may name the user's folders.
		a.log.Warn("the record of when app sessions are recorded cannot be written")
		return false
	}
	return true
}

// appHooksIn says whether the settings file holds hooks of the gateway's; known is false when it
// cannot be read as settings.
func appHooksIn(file string) (has, known bool) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	view := claudecode.AppHooksView(data)
	return len(view) > 0, view != nil
}
