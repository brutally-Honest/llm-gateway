package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// How many days of data a new config keeps (spec 075). Install asks only when it writes a new
// config; an existing one is never changed because of this. Deleting is final, so every
// doubt is settled for keeping everything.

// keepSuggested is what Enter takes; keepTries is how often the question is asked.
const (
	keepSuggested = 30
	keepTries     = 3
)

const (
	keepQuestion = "How many days of data should the gateway keep?"
	keepForGood  = "Older sessions are deleted for good, whole, by their last activity."
	keepWrong    = "Type a whole number of days from 1 to 36500, or forever."
)

// StorePlan is what a store that is already there holds, and what a number of days would
// delete of it now. cmd/gateway reads it: install does not know the store.
type StorePlan struct {
	Total int // sessions in the store
	// What would go; all zero for a plan of no days.
	Sessions, Calls, HookEvents, Effects, BlobFiles int
	BlobBytes, InlineBytes                          int64
	Deletes                                         bool // anything at all would go
}

// keepChoice is the number a new config gets, 0 for forever.
type keepChoice struct{ days int }

// keepText is a number of days in words.
func keepText(days int) string {
	switch days {
	case 0:
		return "forever"
	case 1:
		return "1 day"
	}
	return strconv.Itoa(days) + " days"
}

// keepArg is a number of days as the command takes it.
func keepArg(days int) string {
	if days == 0 {
		return "forever"
	}
	return strconv.Itoa(days)
}

// parseKeepAnswer reads a typed answer: digits from 1 to config.MaxKeepDays, or "forever".
func parseKeepAnswer(v string) (int, bool) {
	if strings.EqualFold(v, "forever") {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || strconv.Itoa(n) != v || n < 1 || n > config.MaxKeepDays {
		return 0, false
	}
	return n, true
}

// mayHoldData says the store of dir may be there. Unlike hasStore it follows a symlink, as the
// gateway does, and counts a database that cannot be looked at, and one behind a symlink that
// leads nowhere now, as with a disk that is not connected: only one that is surely not there
// holds nothing a number could delete.
func mayHoldData(dir string) bool {
	db := filepath.Join(dir, "gateway.db")
	if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
		return true
	}
	for p := db; ; p = filepath.Dir(p) {
		if st, err := os.Lstat(p); err == nil {
			return st.Mode()&fs.ModeSymlink != 0
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

// chooseKeep settles the number for a new config: --keep-days, else the question, else
// forever. With a config already there it asks nothing: keepNote says what that one has.
func chooseKeep(e *Env, p Paths, o InstallOptions) keepChoice {
	if _, exists, err := readMaybe(p.Config); exists || err != nil {
		return keepChoice{}
	}
	dir := serviceDataDir(e, o.NoService)
	stored := dir != "" && mayHoldData(dir)
	if o.KeepDays != nil {
		days := *o.KeepDays
		if days > 0 && stored {
			days = e.confirmKeep(p, o, dir, days)
		}
		return keepChoice{days}
	}
	if o.Yes || o.DryRun || e.answers() == nil {
		return keepChoice{}
	}
	e.heading("Keeping data")
	if stored {
		e.para(e.holds(p, dir))
	}
	e.para(keepForGood)
	days := e.askKeep()
	if days > 0 && stored {
		days = e.confirmKeep(p, o, dir, days)
	}
	e.printf("\n")
	return keepChoice{days}
}

// askKeep asks for the number. Enter takes the suggested one; the end of the input, and
// keepTries wrong answers, take forever.
func (e *Env) askKeep() int {
	in := e.answers()
	for range keepTries {
		e.printf("%s [%d, or forever] ", keepQuestion, keepSuggested)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			e.printf("\n")
			e.para("No answer, so data is kept forever.")
			return 0
		}
		v := strings.TrimSpace(line)
		if v == "" {
			return keepSuggested
		}
		if days, ok := parseKeepAnswer(v); ok {
			return days
		}
		e.para(keepWrong)
	}
	e.para(fmt.Sprintf("%d answers were not a number of days, so data is kept forever.", keepTries))
	return 0
}

// holds says how much the store in dir has.
func (e *Env) holds(p Paths, dir string) string {
	s := "The store in " + p.tilde(dir) + " already holds " + humanBytes(dirSize(dir))
	if e.PlanStore != nil {
		if plan, err := e.PlanStore(dir, 0); err == nil {
			n := "sessions"
			if plan.Total == 1 {
				n = "session"
			}
			s += fmt.Sprintf(" (%d %s)", plan.Total, n)
		}
	}
	return s + "."
}

// confirmKeep shows what days would delete from the store that is there and gives back the
// number to write: days after a yes (or --yes), else forever. A plan that cannot be made is
// forever too: nobody can say yes to what was not shown.
func (e *Env) confirmKeep(p Paths, o InstallOptions, dir string, days int) int {
	var plan StorePlan
	err := errors.New("the store cannot be read")
	if e.PlanStore != nil {
		plan, err = e.PlanStore(dir, days)
	}
	if err != nil {
		e.para(fmt.Sprintf("What %s would delete from the store in %s cannot be shown (%v), so data is kept forever. "+
			"After the install, run: gateway keep-days %d", keepText(days), p.tilde(dir), err, days))
		return 0
	}
	if !plan.Deletes {
		e.para(fmt.Sprintf("Nothing in the store in %s would be deleted today with %s.", p.tilde(dir), keepText(days)))
	} else {
		e.para(fmt.Sprintf("Keeping %s would delete from the store in %s: %d of %d sessions, %d calls, %d hook events "+
			"and %d effects, about %s on the disk and %s inside the database. They cannot be brought back; the first "+
			"cleanup runs a minute after the gateway starts.", keepText(days), p.tilde(dir), plan.Sessions, plan.Total,
			plan.Calls, plan.HookEvents, plan.Effects, humanBytes(uint64(max(0, plan.BlobBytes))),
			humanBytes(uint64(max(0, plan.InlineBytes)))))
	}
	switch {
	case o.Yes, !plan.Deletes && o.KeepDays != nil && e.answers() == nil: // nothing goes, and it was asked for
		return days
	case o.DryRun:
		e.para("A real run asks for a yes before it takes this number.")
		return days
	case e.ask(fmt.Sprintf("Keep data for %s?", keepText(days)), !plan.Deletes):
		return days
	}
	e.para("Data is kept forever.")
	return 0
}

// keepNote is what the summary and the dry run say about the number; existing says the
// config was there before this run.
func keepNote(o InstallOptions, days int, existing bool) string {
	s := "Data is kept forever: nothing is deleted by itself."
	if days > 0 {
		s = fmt.Sprintf("Data is kept for %s: a session with no activity for longer is deleted for good.", keepText(days))
	}
	switch {
	case existing && o.KeepDays != nil:
		return s + " --keep-days changes nothing, because the config exists. To change it, run: gateway keep-days " + keepArg(*o.KeepDays)
	case days == 0:
		return s + " To change it, run: gateway keep-days " + strconv.Itoa(keepSuggested)
	}
	return s + " To change it, run: gateway keep-days"
}
