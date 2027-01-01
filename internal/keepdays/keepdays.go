// Package keepdays is the number of days the gateway keeps data (capture.keep_days) while it
// runs (spec 075): what the config file says now, what counts as an answer and what does not,
// and when the next cleanup runs. The file is the only place where the number is kept.
//
// Deleting is final, so every doubt is settled for keeping: a file that is missing, empty,
// half written or not valid leaves the last good number in use.
package keepdays

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/configedit"
)

// EnvName is the variable that wins over the config file.
const EnvName = "GATEWAY_CAPTURE_KEEP_DAYS"

// Key is the config key, dotted, as in config.Source.EnvOverrides.
const Key = "capture.keep_days"

// Where the number comes from.
const (
	SourceFile = "file"
	SourceEnv  = "environment"
	SourceNone = "not_set" // no key and no variable: forever
)

// Why the number cannot be changed here. The codes are part of the JSON outputs.
const (
	CodeEnv    = "environment_set"
	CodeNoFile = "no_config_file"
	CodeUnsafe = "config_not_editable"
)

// RestFor is how long a file must have rested before a change in it counts (D6).
const RestFor = 5 * time.Second

// ErrEnv and ErrNoFile are the saves that have no file to write to.
var (
	ErrEnv    = errors.New(EnvName + " is set, and it wins over the config file")
	ErrNoFile = errors.New("the gateway runs without a config file")
)

// Options are what a Setting starts from.
type Options struct {
	// Path is the config file the gateway loaded; "" when it runs without one, and Default is
	// then the file it would read.
	Path, Default string
	// Env says the number came from the environment.
	Env bool
	// Days is the number the gateway started with; 0 is forever.
	Days int
	Load configedit.Loader
	Log  *zap.Logger
	Now  func() time.Time // nil is time.Now
	Rest time.Duration    // how long a change must stay the same before it counts; 0 is RestFor
}

// Setting is the number in use. Its methods are safe for concurrent use.
type Setting struct {
	o      Options
	fileID string // PathID of the file at the start

	// io orders everything that reads or writes the file, and the start of a cleanup, so a
	// save and a scheduled cleanup never cross.
	io sync.Mutex
	// seenRev and seenAt are the content last read and when it was first read.
	seenRev string
	seenAt  time.Time

	// mu guards what the readers take; it is never held over a file operation.
	mu      sync.Mutex
	days    int
	problem string
	next    time.Time
}

// New returns the number the gateway started with.
func New(o Options) *Setting {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = zap.NewNop()
	}
	for _, p := range []*string{&o.Path, &o.Default} {
		if *p != "" {
			if abs, err := filepath.Abs(*p); err == nil {
				*p = abs
			}
		}
	}
	if o.Rest == 0 {
		o.Rest = RestFor
	}
	s := &Setting{o: o, days: o.Days}
	if o.Path != "" {
		s.fileID = PathID(o.Path)
	}
	if !o.Env {
		if days, problem := InFile(o.Path, o.Days); problem != "" {
			s.days = days
			s.keep(problem)
		}
	}
	return s
}

// InFile is the number a gateway starts with when the loader read days from the file at path:
// days, or forever with the problem when the file ends in the middle of the number.
func InFile(path string, days int) (int, string) {
	if path == "" || days == 0 {
		return days, ""
	}
	if f, err := configedit.Read(path); err == nil && cutOff(f.Data, days, 0) {
		return 0, problemCutOff
	}
	return days, ""
}

const problemCutOff = "the config file ends right after the number, so it may be cut off; end that line"

// FileID is PathID of the config file, "" when the gateway runs without one.
func (s *Setting) FileID() string { return s.fileID }

// Doubt reads the file and says whether it is no answer now: missing, half written or not valid.
func (s *Setting) Doubt() bool {
	s.Refresh()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.days > 0 && s.problem != ""
}

// State is the number and all that is said about it.
type State struct {
	Days   int    // 0 is forever
	Source string // one of the Source constants
	File   string // the config file; the one that would be read when there is none
	// Editable says a save can work; else Code and Reason say why not.
	Editable     bool
	Code, Reason string
	// Problem says why the file's present content is not used; "" when it is.
	Problem string
	// Next is when the next cleanup runs; zero when nothing is deleted by itself.
	Next time.Time
	// Rev names the file's content; a save hands it back.
	Rev string
}

// Days is the number in use; 0 is forever.
func (s *Setting) Days() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.days
}

// SetNext records when the schedule is next due.
func (s *Setting) SetNext(t time.Time) {
	s.mu.Lock()
	s.next = t
	s.mu.Unlock()
}

// Brief is the number, its source and the next cleanup, from memory alone: it never waits for
// a file, so a health check can ask.
func (s *Setting) Brief() (days int, source string, next time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	source = SourceFile
	switch {
	case s.o.Env:
		source = SourceEnv
	case s.days == 0:
		source = SourceNone
	}
	if s.days > 0 {
		next = s.next
	}
	return s.days, source, next
}

// State reads the file again and says what is in use.
func (s *Setting) State() State {
	s.io.Lock()
	defer s.io.Unlock()
	s.refresh()
	return s.state()
}

func (s *Setting) state() State {
	st := State{File: s.o.Path}
	st.Days, st.Source, st.Next = s.Brief()
	s.mu.Lock()
	st.Problem = s.problem
	s.mu.Unlock()
	switch {
	case s.o.Env:
		st.Code, st.Reason = CodeEnv, EnvName+" is set for the gateway, and it wins over the config file. Change it where it is set, then restart the gateway."
		return st
	case s.o.Path == "":
		st.File = s.o.Default
		st.Code, st.Reason = CodeNoFile, "The gateway runs without a config file."
		return st
	}
	f, err := configedit.Read(s.o.Path)
	if err == nil {
		st.Rev = f.Rev()
		if _, lerr := s.o.Load(s.o.Path); lerr != nil {
			err = &configedit.UnsafeError{Why: "it is not valid: " + configedit.Reason(lerr)}
		} else {
			err = f.CheckKeepDays()
		}
	}
	if err != nil {
		st.Code, st.Reason = CodeUnsafe, "The config file cannot be changed safely: "+why(err)+"."
		return st
	}
	st.Editable = true
	return st
}

// why is an error of configedit in the words that follow "cannot be changed safely".
func why(err error) string {
	var u *configedit.UnsafeError
	switch {
	case errors.As(err, &u):
		return u.Why
	case errors.Is(err, os.ErrNotExist):
		return "it is not there any more"
	}
	return "it cannot be read"
}

// Refresh takes up a change of the file, if there is one that counts.
func (s *Setting) Refresh() {
	s.io.Lock()
	defer s.io.Unlock()
	s.refresh()
}

// refresh reads the file and puts its number in use when it is an answer. It returns the
// number of a valid file that has not rested yet, and whether there is one. io is held.
func (s *Setting) refresh() (fresh int, unrested bool) {
	if s.o.Env || s.o.Path == "" {
		return 0, false
	}
	f, err := configedit.Read(s.o.Path)
	if err != nil {
		s.keep("the config file is missing or cannot be read")
		return 0, false
	}
	if len(bytes.TrimSpace(f.Data)) == 0 {
		s.keep("the config file is empty")
		return 0, false
	}
	cfg, err := s.o.Load(s.o.Path)
	if err != nil {
		s.keep("the config file is not valid: " + configedit.Reason(err))
		return 0, false
	}
	now, rev := s.o.Now(), f.Rev()
	// The loader reads the file itself: the number is this content's only if it is still there.
	if again, err := configedit.Read(s.o.Path); err != nil || again.Rev() != rev {
		return 0, false
	}
	if rev != s.seenRev || now.Before(s.seenAt) {
		s.seenRev, s.seenAt = rev, now
	}
	days, inUse := cfg.Capture.KeepDays, s.Days()
	if days == inUse {
		s.keep("")
		return 0, false
	}
	if cutOff(f.Data, days, inUse) {
		s.keep(problemCutOff)
		return 0, false
	}
	if now.Sub(s.seenAt) < s.o.Rest { // not the file's own time: a copy can bring an old one
		return days, true
	}
	s.use(days)
	next := time.Time{}
	if days > 0 {
		_, _, next = s.Brief()
	}
	msg := "capture.keep_days changed in the config file"
	if days > 0 && (inUse == 0 || days < inUse) {
		msg = "capture.keep_days changed in the config file: the next cleanup deletes more"
	}
	s.o.Log.Info(msg, zap.Int("keep_days", days), zap.Int("before", inUse), zap.Time("next_cleanup", next))
	return 0, false
}

// keep leaves the number in use and records why the file's is not taken; "" is no problem.
func (s *Setting) keep(problem string) {
	s.mu.Lock()
	was := s.problem
	s.problem = problem
	days := s.days
	s.mu.Unlock()
	if problem != "" && problem != was {
		s.o.Log.Warn("capture.keep_days stays as it was: "+problem, zap.Int("keep_days", days))
	}
}

func (s *Setting) use(days int) {
	s.mu.Lock()
	s.days, s.problem = days, ""
	s.mu.Unlock()
}

// lastIsKeep matches a text whose very last thing is the number.
var lastIsKeep = regexp.MustCompile(`keep_days["']?\s*:\s*(?:!\S+\s+)?["']?\+?[0-9]+$`)

// cutOff says a number that would delete more may be the beginning of a longer one, cut off by
// a write that did not finish: it is the last thing in the file, with no line ending after it.
func cutOff(data []byte, days, inUse int) bool {
	return days > 0 && (inUse == 0 || days < inUse) && lastIsKeep.Match(data)
}

// BeforeRun reads the file one last time and calls start with the number to clean up by,
// while no save can happen; start must only reserve the cleanup. It does not call start when
// data is kept forever. A change that has not rested yet can stop the cleanup or make it
// delete less, never more (D7).
func (s *Setting) BeforeRun(start func(days int)) {
	s.io.Lock()
	defer s.io.Unlock()
	fresh, unrested := s.refresh()
	days := s.Days()
	if unrested {
		if fresh == 0 {
			days = 0
		} else if days > 0 {
			days = max(days, fresh)
		}
	}
	if days > 0 {
		start(days)
	}
}

// Save writes days to the file, 0 for forever, and puts it in use at once. rev is the
// content the person's decision was made on.
func (s *Setting) Save(days int, rev string) error {
	s.io.Lock()
	defer s.io.Unlock()
	switch {
	case s.o.Env:
		return ErrEnv
	case s.o.Path == "":
		return ErrNoFile
	case rev == "":
		return configedit.ErrChanged
	}
	f, err := configedit.SaveKeepDays(s.o.Path, days, rev, s.o.Load)
	if err != nil {
		return err
	}
	before := s.Days()
	s.use(days)
	s.seenRev, s.seenAt = f.Rev(), s.o.Now()
	s.o.Log.Info("capture.keep_days saved", zap.Int("keep_days", days), zap.Int("before", before))
	return nil
}

// LoaderFor is load with the environment as it is but for EnvName, which would hide the file.
func LoaderFor(lookupEnv func(string) (string, bool), upstreams []config.UpstreamSpec) configedit.Loader {
	env := func(k string) (string, bool) {
		if k == EnvName || lookupEnv == nil {
			return "", false
		}
		return lookupEnv(k)
	}
	return func(path string) (config.Config, error) {
		cfg, _, err := config.Load(config.Options{Path: path, LookupEnv: env, Upstreams: upstreams})
		return cfg, err
	}
}

// PathID tells one file or folder from another: a hash of its real path.
func PathID(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:8])
}
