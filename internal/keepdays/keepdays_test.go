package keepdays

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/configedit"
)

// env is a config file and a clock the test moves.
type env struct {
	t    *testing.T
	path string
	now  time.Time
	s    *Setting
}

func newEnv(t *testing.T, text string, days int) *env {
	t.Helper()
	e := &env{t: t, path: filepath.Join(t.TempDir(), "config.yaml"), now: time.Now()}
	e.write(text)
	e.s = New(Options{Path: e.path, Days: days, Load: LoaderFor(nil, nil), Now: func() time.Time { return e.now }})
	e.s.SetNext(e.now.Add(time.Hour))
	return e
}

func (e *env) write(text string) {
	e.t.Helper()
	if err := os.WriteFile(e.path, []byte(text), 0o600); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chtimes(e.path, e.now, e.now); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) later(d time.Duration) { e.now = e.now.Add(d); e.s.Refresh() }

func (e *env) runs() (days int) {
	e.s.BeforeRun(func(n int) { days = n })
	return days
}

// AC16: a change by hand counts once the file has rested, up and down and to forever.
func TestChangeByHand(t *testing.T) {
	e := newEnv(t, "capture:\n  workers: 1\n", 0)
	for _, c := range []struct {
		text string
		want int
	}{{"capture:\n  keep_days: 30\n", 30}, {"capture:\n  keep_days: 3\n", 3}, {"capture:\n  keep_days: 90\n", 90}, {"log_level: info\n", 0}} {
		before := e.s.Days()
		e.write(c.text)
		e.s.Refresh()
		if e.s.Days() != before {
			t.Errorf("%q counted before it rested", c.text)
		}
		e.later(6 * time.Second)
		if e.s.Days() != c.want {
			t.Errorf("%q: %d days, want %d", c.text, e.s.Days(), c.want)
		}
	}
}

// R2: nothing but a whole, valid file is an answer, however long it stays; the last good
// number stays, and with none nothing is deleted.
func TestMistakesAreNoAnswer(t *testing.T) {
	for name, text := range map[string]string{
		"missing":      "-",
		"empty":        "",
		"blank":        "\n\n",
		"broken yaml":  "capture:\n  keep_days: [3\n",
		"zero":         "capture:\n  keep_days: 0\n",
		"not a number": "capture:\n  keep_days: soon\n",
		"unknown key":  "capture:\n  keep_days: 3\n  kep: 1\n",
		"cut off":      "capture:\n  keep_days: 3",
		"two captures": "capture:\n  keep_days: 3\ncapture:\n  keep_days: 4\n",
	} {
		for _, inUse := range []int{30, 0} {
			e := newEnv(t, "capture:\n  keep_days: 30\n", inUse)
			if text == "-" {
				if err := os.Remove(e.path); err != nil {
					t.Fatal(err)
				}
			} else {
				e.write(text)
			}
			e.s.Refresh()
			e.later(time.Hour)
			if e.s.Days() != inUse || e.runs() != inUse {
				t.Errorf("%s: %d days in use, want %d", name, e.s.Days(), inUse)
			}
			if st := e.s.State(); st.Problem == "" || st.Days != inUse {
				t.Errorf("%s: state %+v", name, st)
			}
		}
	}
}

// R2: an unreadable file is no answer either.
func TestUnreadableIsNoAnswer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	e := newEnv(t, "capture:\n  keep_days: 3\n", 30)
	if err := os.Chmod(e.path, 0); err != nil {
		t.Fatal(err)
	}
	e.later(time.Hour)
	if e.s.Days() != 30 {
		t.Errorf("days %d", e.s.Days())
	}
}

// D26: a number at the very end of the file, with no line ending, may be cut off: it never starts
// a deletion or makes one bigger, also when the gateway starts on it. It can delete less.
func TestNumberWithNoLineEnding(t *testing.T) {
	for _, c := range []struct{ inUse, inFile, want int }{{60, 3, 60}, {30, 7, 30}, {0, 3, 0}, {3, 3, 0}, {30, 90, 90}} {
		start := c.inUse
		text := "capture:\n  workers: 1\n"
		if c.inUse == c.inFile { // the gateway starts on that very file
			text = fmt.Sprintf("capture:\n  keep_days: %d", c.inFile)
		}
		e := newEnv(t, text, start)
		e.write(fmt.Sprintf("capture:\n  keep_days: %d", c.inFile))
		e.s.Refresh()
		e.later(time.Hour)
		if e.s.Days() != c.want || e.runs() != c.want {
			t.Errorf("%d in use, %d in the file: %d, want %d", c.inUse, c.inFile, e.s.Days(), c.want)
		}
		if st := e.s.State(); (st.Problem == "") != (c.want == c.inFile) {
			t.Errorf("%+v: problem %q", c, st.Problem)
		}
	}
	// A save ends the line, so the next start uses it.
	e := newEnv(t, "capture:\n  keep_days: 30", 30)
	if err := e.s.Save(7, e.s.State().Rev); err != nil {
		t.Fatal(err)
	}
	if days, problem := InFile(e.path, 7); days != 7 || problem != "" {
		t.Errorf("after a save: %d, %q", days, problem)
	}
}

// A file whose own time is old, as a copy that keeps it, must rest like any other.
func TestOldFileTimeMustRestToo(t *testing.T) {
	e := newEnv(t, "log_level: info\n", 0)
	e.write("capture:\n  keep_days: 3\n")
	old := e.now.Add(-24 * time.Hour)
	if err := os.Chtimes(e.path, old, old); err != nil {
		t.Fatal(err)
	}
	e.s.Refresh()
	if e.s.Days() != 0 {
		t.Error("counted at first sight")
	}
	e.later(6 * time.Second)
	if e.s.Days() != 3 {
		t.Errorf("days %d after its rest", e.s.Days())
	}
}

// AC17, D7: a change made a moment before the run stops it or makes it delete less, and never
// starts it or makes it delete more.
func TestBeforeRunTakesTheSaferNumber(t *testing.T) {
	for _, c := range []struct {
		inUse int
		text  string
		want  int
	}{
		{30, "log_level: info\n", 0},
		{30, "capture:\n  keep_days: 90\n", 90},
		{30, "capture:\n  keep_days: 7\n", 30},
		{0, "capture:\n  keep_days: 7\n", 0},
	} {
		e := newEnv(t, c.text, c.inUse)
		if got := e.runs(); got != c.want {
			t.Errorf("%d in use, %q a moment old: runs with %d, want %d", c.inUse, c.text, got, c.want)
		}
	}
}

// AC14, AC15: a save on other content than the person saw writes nothing.
func TestSave(t *testing.T) {
	e := newEnv(t, "capture:\n  keep_days: 90 # mine\n", 90)
	rev := e.s.State().Rev
	if err := e.s.Save(30, rev); err != nil {
		t.Fatal(err)
	}
	if e.s.Days() != 30 {
		t.Errorf("days %d right after the save", e.s.Days())
	}
	for _, old := range []string{rev, ""} {
		if err := e.s.Save(7, old); !errors.Is(err, configedit.ErrChanged) {
			t.Errorf("rev %q: err %v", old, err)
		}
	}
	b, _ := os.ReadFile(e.path)
	if string(b) != "capture:\n  keep_days: 30 # mine\n" || e.s.Days() != 30 {
		t.Errorf("file %q, days %d", b, e.s.Days())
	}
	if err := e.s.Save(0, e.s.State().Rev); err != nil || e.s.Days() != 0 {
		t.Errorf("forever: err %v, days %d", err, e.s.Days())
	}
	if st := e.s.State(); !st.Next.IsZero() || st.Source != SourceNone {
		t.Errorf("forever: %+v", st)
	}
}

// AC10, E1, E2, E3: what cannot be changed says why, and a save refuses.
func TestNotEditable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("capture: {workers: 1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	load := LoaderFor(nil, nil)
	for code, o := range map[string]Options{
		CodeEnv:    {Path: path, Env: true, Days: 30, Load: load},
		CodeNoFile: {Default: "config.yaml", Load: load},
		CodeUnsafe: {Path: path, Load: load},
	} {
		s := New(o)
		st := s.State()
		if st.Editable || st.Code != code || st.Reason == "" || st.Days != o.Days || !filepath.IsAbs(st.File) {
			t.Errorf("%s: %+v", code, st)
		}
		if err := s.Save(7, st.Rev+"x"); err == nil {
			t.Errorf("%s: saved", code)
		}
	}
}

// The loader leaves out the one variable that would hide the file's number.
func TestLoaderForSkipsTheVariable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("capture:\n  keep_days: 9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	load := LoaderFor(func(k string) (string, bool) {
		switch k {
		case EnvName:
			return "5", true
		case "GATEWAY_LOG_LEVEL":
			return "debug", true
		}
		return "", false
	}, nil)
	cfg, err := load(path)
	if err != nil || cfg.Capture.KeepDays != 9 || !strings.EqualFold(cfg.LogLevel, "debug") {
		t.Errorf("days %d, level %s, err %v", cfg.Capture.KeepDays, cfg.LogLevel, err)
	}
}
