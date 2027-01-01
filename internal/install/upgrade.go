package install

import (
	"context"
	"errors"
	"fmt"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// storeUpgrade is the upgrade of a store an older gateway wrote (spec 079). Install does it
// itself, with the service stopped, so the person sees how far it is and the wait for the new
// gateway begins when it is done. It comes before any file is written: when it fails, the
// gateway that was there can start again on the store it knows.
type storeUpgrade struct {
	dir    string
	calls  int
	pause  [][]string // stop the service for the time of it; none when it is not loaded
	resume bool       // it ran before, so it is started again when the upgrade fails
}

// installRoom is kept free beside what the upgrade needs, for the files install writes after it.
const installRoom = 64 << 20

func storeDir(p Paths, cfg config.Config) string {
	if cfg.Capture.Dir != "" {
		return cfg.Capture.Dir
	}
	return p.DataDir
}

// planUpgrade looks whether the store needs an upgrade and adds it to the plan. It fails when the
// disk is too full for it, before anything is stopped.
func planUpgrade(e *Env, c Client, p Paths, cfg config.Config, pl *plan) error {
	dir := storeDir(p, cfg)
	if dir == "" || !cfg.Capture.Enabled {
		return nil
	}
	need, err := store.CheckUpgrade(context.Background(), dir)
	switch {
	case errors.Is(err, store.ErrUpgrading):
		return fmt.Errorf("the store in %s is being upgraded right now; run gateway install again when that is done", p.tilde(dir))
	case err != nil || need == nil:
		return nil // a store that cannot be read is for the gateway's start to report
	}
	if !pl.service {
		pl.notes = append(pl.notes, fmt.Sprintf("The store in %s is from an older gateway (%d calls). The gateway upgrades it when you start it, "+
			"before it answers; that can take some minutes.", p.tilde(dir), need.Calls))
		return nil
	}
	if free, ok := e.FreeBytes(dir); ok && free < need.Need+installRoom {
		return fmt.Errorf("upgrading the store in %s needs about %s of free disk space and %s is free; free some space and run gateway install again",
			p.tilde(dir), humanBytes(need.Need+installRoom), humanBytes(free))
	}
	svc := e.service()
	st := svc.Status(p)
	u := &storeUpgrade{dir: dir, calls: need.Calls, resume: st.Running}
	if st.Loaded {
		u.pause = svc.PauseCommands(p)
	}
	pl.upgrade = u
	pl.commands = svc.ResumeCommands(p, pl.restart)
	if u.resume {
		pl.notes = append(pl.notes, fmt.Sprintf("The gateway is stopped while its store is upgraded, which can take some minutes. Until it is back an open `%s` session gets "+
			"no answer, and a new one is not recorded. Close the open ones first.", c.Binary))
	}
	return nil
}

// planText is the upgrade's line in the plan and in the dry run.
func (u *storeUpgrade) planText() string {
	return fmt.Sprintf("store the repeated messages of its %d calls once, compare every call with what was stored, then make the file smaller", u.calls)
}

// upgradeError is an upgrade that did not go through: nothing was written, and the store is as
// it was.
type upgradeError struct {
	Err     error
	Stopped bool   // by the person, with Ctrl+C
	Again   bool   // the gateway that ran before runs again
	Fix     string // how to start it, when it does not
	Unknown bool   // the store could not be read afterwards
}

func (e *upgradeError) Error() string { return e.Err.Error() }
func (e *upgradeError) Unwrap() error { return e.Err }

// runUpgrade stops the service and upgrades the store. Only when the store is as it was does it
// fail, or when that cannot be said, and then the gateway that ran before is started again. The end
// of ctx ends the upgrade at the next safe point.
func runUpgrade(ctx context.Context, e *Env, p Paths, u *storeUpgrade) error {
	svc := e.service()
	fail := func(err error, unknown bool) error {
		out := &upgradeError{Err: err, Stopped: ctx.Err() != nil, Unknown: unknown}
		if !u.resume {
			return out
		}
		// The unit or plist and the binary are still the old ones.
		if start := svc.Start(p, restartWhy{}); start != nil {
			out.Fix = svc.StartHint(p)
			var down *startError
			if errors.As(start, &down) {
				out.Fix = down.Fix
			}
			return out
		}
		out.Again = true
		return out
	}
	if len(u.pause) > 0 {
		if err := svc.Pause(p); err != nil {
			return fail(fmt.Errorf("stopping the gateway for the upgrade of its store: %w", err), false)
		}
	}
	before := dirSize(u.dir)
	began := time.Now()
	show, end := e.progress()
	s, err := store.OpenWith(ctx, u.dir, zap.NewNop(), store.OpenOptions{Progress: func(up store.UpgradeProgress) { show(up.Step, up.Words()) }})
	end()
	if err == nil {
		_ = s.Close() // it opened, so it is upgraded
	} else if left, cerr := store.CheckUpgrade(context.Background(), u.dir); cerr != nil || left != nil {
		// Step 1 is what counts: with it the store is upgraded, whatever came after.
		return fail(err, cerr != nil)
	}
	took := time.Since(began).Round(time.Second)
	if err != nil || fileToShrink(u.dir) {
		e.item(0, markTodo, fmt.Sprintf("Store upgraded and complete in %s, but its file is not smaller yet: the gateway tries again at each start, before it answers. "+
			"`gateway doctor` says what it needs.", took))
		if ctx.Err() != nil {
			e.para("The install goes on, because the gateway from before cannot open this store.")
		}
		e.printf("\n")
		return nil
	}
	e.item(0, markOK, fmt.Sprintf("Store upgraded in %s: %s before, %s now", took, humanBytes(before), humanBytes(dirSize(u.dir))))
	e.printf("\n")
	return nil
}

// shrinkNeed is the free space a file that is still to be made smaller needs; 0 when none is.
func shrinkNeed(dir string) (uint64, error) {
	r, err := store.OpenReader(dir)
	if err != nil {
		return 0, err
	}
	defer func() { _ = r.Close() }()
	return r.WithContext(context.Background()).FileToShrink()
}

func fileToShrink(dir string) bool {
	need, err := shrinkNeed(dir)
	return err == nil && need > 0
}

// progress shows a long step: on a terminal one line that is written again, else a line for
// each step and one every ten seconds.
func (e *Env) progress() (show func(step, words string), end func()) {
	if e.Style {
		return func(_, words string) { e.printf("\r\x1b[KUpgrading the store: %s", words) }, func() { e.printf("\r\x1b[K") }
	}
	var was string
	var last time.Time
	return func(step, words string) {
		if step == was && time.Since(last) < 10*time.Second {
			return
		}
		was, last = step, time.Now()
		e.hang("", "Upgrading the store: "+words)
	}, func() {}
}

// upgradeSignals ends ctx at Ctrl+C, or a closed terminal. They are held until the new gateway is
// started, so that none of them leaves the gateway stopped with no word about it.
func (e *Env) upgradeSignals() (context.Context, context.CancelFunc) {
	if e.Interrupts == nil {
		return context.WithCancel(context.Background())
	}
	return e.Interrupts(context.Background())
}

// interrupts ends ctx at Ctrl+C, a stop of the process or a closed terminal.
func interrupts(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
}

// sayUpgradeFailed tells what happened and how things are now.
func sayUpgradeFailed(e *Env, err *upgradeError) {
	what := "The store could not be upgraded: " + strings.TrimSuffix(err.Error(), ".") + "."
	if err.Stopped {
		what = "The upgrade of the store was stopped."
	}
	if err.Unknown {
		e.hang("", what+" The store cannot be read now, so it is not known whether it is upgraded. Nothing was installed.")
		if err.Again {
			e.hang("", "The gateway that was installed before was started, but cannot open an upgraded store. When the disk is fine again, run gateway install again.")
			return
		}
	} else {
		e.hang("", what+" The store is as it was, and nothing was installed.")
	}
	switch {
	case err.Again:
		e.hang("", "The gateway that was installed before runs again. Run gateway install again when you are ready.")
	case err.Fix != "":
		e.printf("The gateway is not running. Start the one that was installed before with:\n")
		e.command("    ", err.Fix)
	}
}
