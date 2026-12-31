package sessionfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

const (
	defaultWait  = 6 * time.Second
	defaultFirst = 100 * time.Millisecond
	defaultQuiet = 3 * time.Second
	defaultWatch = 10 * time.Minute
	// maxStep is the longest wait between two reads of a file that is watched.
	maxStep = time.Second
	// restStep is that wait once the file rests in the middle of a turn: a tool or the model is
	// at work, and the event that says it is done may never come.
	restStep = 5 * time.Second
	// maxFiles is how many files' states stay in memory, and keepIdle for how long after the
	// last read. One that is gone is built again from the file.
	maxFiles = 64
	keepIdle = 30 * time.Minute
	// maxAgentFiles is how many subagent files of one session are looked at.
	maxAgentFiles = 1000
	// restAfter is how long a file must be unchanged after a start to take a reply that does not
	// say it is whole: whoever wrote it is gone by then.
	restAfter = 10 * time.Minute
)

// Store is where the calls and the places go.
type Store interface {
	FilePlaceOf(ctx context.Context, id store.SessionIdent, agent string) (store.FilePlace, error)
	SaveFileRead(ctx context.Context, r store.FileRead) (saved []string, err error)
}

// Config is what a Reader needs.
type Config struct {
	Store  Store
	Format Format
	// Roots are the only folders files are read from.
	Roots []string
	// Parsers finds a protocol's parser by name; nil when there is none.
	Parsers func(protocol string) core.Parser
	// OnStored, when set, is called on the reader's goroutine with the calls a read stored.
	OnStored func([]*core.Exchange)
	Log      *zap.Logger
	// Wait is how long a file is read again after a turn ended, until the turn's reply is
	// there, and First the time before the second read; each wait after it is twice as long.
	// 0 is the default of each.
	Wait, First time.Duration
	// Quiet is how long a file must not have grown for its last reply to be taken without an
	// event that has its text; 0 is the default.
	Quiet time.Duration
	// Watch is for how long a file that rests in the middle of a turn is looked at without a new
	// event; 0 is the default.
	Watch time.Duration
	// Recording says whether these sessions are recorded now, and since when; nil is always.
	Recording func() Recording
}

// Recording is the user's answer. While Off no file is opened. A call that began before Since
// was made while it was off, and is never taken; the zero time leaves none out.
type Recording struct {
	Off   bool
	Since time.Time
}

// Event is a stored hook event of a session whose file is to be read.
type Event struct {
	Session store.SessionIdent
	Phase   core.HarnessPhase
	Files   core.HarnessFiles
	// At is when the event came; the zero time is now.
	At time.Time
	// MissedEnd says that events may have been lost since this one, the end of a turn too.
	MissedEnd bool
}

// job is a file that is watched: read until it has not grown for a while and the turn's reply is
// there. Events of one file that come together are one job.
type job struct {
	path  string    // as the last event named it; "" to look for it
	reply string    // the text the turn ended with, until the file has it
	ended time.Time // when an event last said that the turn, or the subagent, has ended
	last  time.Time // when the session ended; zero while it goes on
	live  bool      // the client sent an event since: an older end of the session is over
	rest  bool      // events may have been missed: take every reply once the file rests
	due   time.Time
	until time.Time // how long the reply is waited for, and a failed read is tried again
	step  time.Duration
	size  int64     // the size at the read before; -1 before the first
	grew  time.Time // when a read last found it larger or smaller
	// looked is set once the files of the session's subagents were looked for.
	looked bool
	// resting says that the file has not grown for a while although its turn goes on.
	resting bool
	// failing says that the last read, or its save, did not work.
	failing bool
}

// stamp is a file as it was when nothing more was to be done with it.
type stamp struct {
	size int64
	mod  time.Time
	at   time.Time // when it was last looked at
	open bool      // a call in it was not taken yet
}

// Reader reads session files on one goroutine of its own. Notify never waits for it.
type Reader struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	closed sync.Once
	done   <-chan error
	wake   chan struct{}

	mu    sync.Mutex
	jobs  map[fileKey]*job
	doing bool

	files map[fileKey]*file // only the goroutine touches it
	used  map[fileKey]time.Time
	still map[fileKey]stamp // subagents' files that were read to their end
}

// New starts a reader. Close stops it.
func New(cfg Config) *Reader {
	if cfg.Wait == 0 {
		cfg.Wait = defaultWait
	}
	if cfg.First == 0 {
		cfg.First = defaultFirst
	}
	if cfg.Quiet == 0 {
		cfg.Quiet = defaultQuiet
	}
	if cfg.Watch == 0 {
		cfg.Watch = defaultWatch
	}
	if cfg.Recording == nil {
		cfg.Recording = func() Recording { return Recording{} }
	}
	ctx, cancel := context.WithCancel(context.Background())
	rd := &Reader{cfg: cfg, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1),
		jobs: map[fileKey]*job{}, files: map[fileKey]*file{}, used: map[fileKey]time.Time{}, still: map[fileKey]stamp{}}
	rd.done = logging.Go(cfg.Log, "session_file_reader", rd.run)
	return rd
}

// Context ends when the reader is closed.
func (rd *Reader) Context() context.Context { return rd.ctx }

// Close stops the reading. What was not read is read after the next start: the store has
// the place. A later call does nothing.
func (rd *Reader) Close() {
	rd.cancel()
	rd.closed.Do(func() { <-rd.done })
}

// Notify asks for the session's file to be read, and those of its subagents: any event will do,
// so no call depends on one of them. It returns at once.
func (rd *Reader) Notify(e Event) {
	if e.Session.Key == "" || rd.cfg.Recording().Off {
		return
	}
	if e.Phase == core.PhasePreTool && !e.MissedEnd {
		return // nothing is new since the event before it
	}
	at := e.At
	if at.IsZero() {
		at = time.Now()
	}
	main := job{path: e.Files.Session, rest: e.MissedEnd, live: true}
	switch e.Phase {
	case core.PhaseTurnEnd, core.PhaseTurnFailed:
		main.reply, main.ended = e.Files.Reply, at
	case core.PhaseSessionEnd:
		main.ended, main.last = at, at
	}
	if e.Files.AgentID == "" {
		rd.add(fileKey{session: e.Session}, main)
		return
	}
	// A subagent's event says nothing of the main agent's turn.
	rd.add(fileKey{session: e.Session}, job{path: e.Files.Session, rest: e.MissedEnd, live: true})
	agent := job{path: e.Files.Agent, rest: e.MissedEnd, live: true}
	if e.Phase == core.PhaseAgentEnd {
		agent.reply, agent.ended = e.Files.Reply, at
	}
	rd.add(fileKey{e.Session, e.Files.AgentID}, agent)
}

// add starts to watch a file, or joins the job there is.
func (rd *Reader) add(key fileKey, j job) {
	now := time.Now()
	j.due, j.until, j.step, j.size = now, now.Add(rd.cfg.Wait), rd.cfg.First, -1
	rd.mu.Lock()
	if old := rd.jobs[key]; old != nil {
		j.join(old)
	}
	rd.jobs[key] = &j
	rd.mu.Unlock()
	select {
	case rd.wake <- struct{}{}:
	default:
	}
}

// join keeps what an older job of the file knew: the newest path counts, and a reply that was not
// found yet is looked for on.
func (j *job) join(old *job) {
	if j.path == "" {
		j.path = old.path
	}
	if j.reply == "" {
		j.reply = old.reply
	}
	if j.ended.IsZero() {
		j.ended = old.ended
	}
	if !j.live {
		j.last, j.live = old.last, old.live
	}
	j.rest, j.size, j.grew = j.rest || old.rest, old.size, old.grew
}

// next takes the job that is due first, or says how long to wait for it.
func (rd *Reader) next() (key fileKey, j *job, wait time.Duration) {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	rd.doing = false
	for k, c := range rd.jobs {
		if j == nil || c.due.Before(j.due) {
			key, j = k, c
		}
	}
	if j == nil {
		return key, nil, time.Hour
	}
	if wait = time.Until(j.due); wait > 0 {
		return key, nil, wait
	}
	delete(rd.jobs, key)
	rd.doing = true
	return key, j, 0
}

// again puts a job back; one that a newer event has started meanwhile goes on in its place.
func (rd *Reader) again(key fileKey, j *job, after time.Duration) {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	if newer := rd.jobs[key]; newer != nil {
		newer.join(j)
		return
	}
	j.due = time.Now().Add(after)
	rd.jobs[key] = j
}

func (rd *Reader) run() error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		key, j, wait := rd.next()
		if j != nil {
			rd.read(key, j)
			if rd.ctx.Err() != nil {
				return nil
			}
			continue
		}
		timer.Reset(wait)
		select {
		case <-rd.ctx.Done():
			return nil
		case <-rd.wake:
		case <-timer.C:
		}
	}
}

// read does one read of a file and queues the next one while there is something to wait for.
func (rd *Reader) read(key fileKey, j *job) {
	defer func() {
		if v := recover(); v != nil {
			logging.LogPanic(rd.cfg.Log, "session file reader panicked", v)
			delete(rd.files, key)
		}
	}()
	rec := rd.cfg.Recording()
	if rec.Off { // turned off since the event
		delete(rd.files, key)
		return
	}
	rd.forgetIdle()
	if key.agent == "" && !j.looked {
		j.looked = true
		rd.agents(key.session, j)
	}
	more, done, err := rd.pass(key, j, rec.Since)
	if err == nil {
		j.failing = false
	}
	switch {
	case rd.ctx.Err() != nil:
	case errors.Is(err, errOutside):
		rd.refuse(key)
	case err != nil:
		if !errors.Is(err, os.ErrNotExist) {
			// Never the path or a line: only what went wrong.
			rd.cfg.Log.Warn("session file not read", zap.String("client", key.session.Client), zap.Error(err))
		}
		if !j.failing { // it can have been watched for long: the time to try again begins here
			j.failing, j.until, j.step = true, time.Now().Add(rd.cfg.Wait), rd.cfg.First
		}
		if time.Now().Before(j.until) {
			rd.later(key, j) // from the stored place
		}
	case more:
		rd.again(key, j, 0) // behind the other files that wait
	case !done:
		rd.later(key, j)
	default:
		if key.agent == "" {
			rd.agents(key.session, j) // one can have ended, or begun, while this file was watched
		}
		if j.rest {
			j.reply = ""
			rd.again(key, j, time.Minute)
		}
	}
}

// later puts a job back after a wait that doubles.
func (rd *Reader) later(key fileKey, j *job) {
	after := min(j.step, maxStep)
	if j.resting {
		after = min(j.step, restStep)
	}
	j.step = min(j.step*2, restStep)
	rd.again(key, j, after)
}

// find looks for the files of a session, or of all its subagents, in every folder of the roots,
// by their names alone; the newest is first. What it finds is checked when it is opened.
func (rd *Reader) find(session string, agents bool) []string {
	pattern, sub := rd.cfg.Format.Patterns(session)
	if agents {
		pattern = sub
	}
	type found struct {
		path string
		mod  time.Time
	}
	var all []found
	for _, root := range rd.cfg.Roots {
		paths, err := filepath.Glob(filepath.Join(globMeta.Replace(root), pattern))
		if err != nil {
			continue
		}
		for _, p := range paths {
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
				all = append(all, found{p, fi.ModTime()})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return b.mod.Compare(a.mod) })
	out := make([]string, len(all))
	for i, f := range all {
		out[i] = f.path
	}
	return out
}

// globMeta are the characters filepath.Glob gives a meaning.
var globMeta = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// agents watches the files of a session's subagents that have changed since they were read: the
// event that names one can be missing, late or wrong.
func (rd *Reader) agents(id store.SessionIdent, j *job) {
	n := 0
	seen := map[string]bool{}
	for _, p := range rd.find(id.Key, true) {
		agent := rd.cfg.Format.AgentID(p)
		if agent == "" || seen[agent] {
			continue // the newest file of each
		}
		if n++; n > maxAgentFiles {
			return
		}
		seen[agent] = true
		key := fileKey{id, agent}
		if was, ok := rd.still[key]; ok && (j.last.IsZero() || !was.open) {
			was.at = time.Now()
			rd.still[key] = was
			if fi, err := os.Stat(p); err == nil && fi.Size() == was.size && fi.ModTime().Equal(was.mod) {
				continue
			}
		}
		rd.add(key, job{path: p, last: j.last, rest: j.rest})
	}
}

// open opens a job's file: the one its event named, else the newest one of the session, or of its
// subagent, in a folder of the roots.
func (rd *Reader) open(key fileKey, j *job) (*os.File, error) {
	owns := func(real string) bool { return rd.cfg.Format.Owns(real, key.session.Key, key.agent) }
	f, first := openFile(rd.cfg.Roots, j.path, owns)
	if first == nil {
		return f, nil
	}
	for _, p := range rd.find(key.session.Key, key.agent != "") {
		if key.agent != "" && rd.cfg.Format.AgentID(p) != key.agent {
			continue
		}
		if f, err := openFile(rd.cfg.Roots, p, owns); err == nil {
			return f, nil
		}
	}
	if j.path == "" {
		first = os.ErrNotExist
	}
	return nil, first
}

// pass reads what is new in a file and takes the calls that are whole. more says there is more to
// read at once, and done that nothing more is to be waited for.
func (rd *Reader) pass(key fileKey, j *job, since time.Time) (more, done bool, err error) {
	f, err := rd.open(key, j)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return false, false, bare(err)
	}
	size, now := fi.Size(), time.Now()
	if size > maxFile {
		return false, false, errOutside
	}
	st, err := rd.state(rd.ctx, key, f, size)
	if err != nil {
		return false, false, err
	}
	rd.used[key] = now
	more, err = st.readLines(rd.ctx, f, size)
	if err == nil {
		st.mark, err = markOf(f, st.pos)
	}
	if err != nil {
		delete(rd.files, key) // read again from the stored place
		return false, false, err
	}
	if j.size >= 0 && size != j.size {
		j.grew = now
	}
	j.size = size
	still := func(d time.Duration) bool { // a time in the future says nothing
		return (fi.ModTime().After(now) || now.Sub(fi.ModTime()) >= d) && now.Sub(j.grew) >= d
	}
	open := true
	if !more {
		over := !now.Before(j.until)
		if j.reply != "" && st.parser.EndTurn(j.reply) {
			j.reply = ""
		}
		quiet := still(rd.cfg.Quiet)
		if quiet {
			st.parser.Settle(j.ended)
			st.parser.Flush(j.last)
		}
		if still(rd.cfg.Watch) {
			// Nothing came for so long that whoever wrote it was stopped.
			st.parser.Settle(fi.ModTime())
		}
		if j.rest && still(restAfter) {
			st.parser.Flush(now.AddDate(100, 0, 0)) // whatever the times in it say
			j.rest = false
		}
		_, open = st.parser.Waiting()
		if !open {
			j.rest = false // nothing was missed
		}
		// The turn had a reply and the file has none it can be told by.
		seen := st.parser.Seen()
		st.silent = over && !j.ended.IsZero() && j.reply != "" && seen.Calls == 0 && seen.Lines > 0
		done = quiet && (j.reply == "" || over)
		if j.resting = done && fi.ModTime().After(j.last) && st.parser.Working() && !still(rd.cfg.Watch); j.resting {
			done = false
		}
	}
	if err := rd.save(rd.ctx, key, st, f, since); err != nil {
		return false, false, err
	}
	if done && key.agent != "" {
		was := rd.still[key]
		rd.still[key] = stamp{size, fi.ModTime(), now, open}
		if was.size != size || !was.mod.Equal(fi.ModTime()) {
			// The end of a subagent can start a turn of the main agent that no event tells of.
			rd.add(fileKey{session: key.session}, job{})
		}
	}
	return more, done, nil
}

// refuse records that a session's file may not be read, so that its page can say so.
func (rd *Reader) refuse(key fileKey) {
	delete(rd.files, key)
	rd.cfg.Log.Warn("session file refused: not a regular file of this session in an allowed folder, or too large",
		zap.String("client", key.session.Client))
	if key.agent != "" {
		return
	}
	_, err := rd.cfg.Store.SaveFileRead(rd.ctx, store.FileRead{Session: key.session, State: store.ReadRefused})
	if err != nil && rd.ctx.Err() == nil {
		rd.cfg.Log.Warn("session file state not stored", zap.Error(err))
	}
}

func (rd *Reader) dropOldest() {
	var oldest fileKey
	var at time.Time
	for k := range rd.files {
		if t := rd.used[k]; at.IsZero() || t.Before(at) {
			oldest, at = k, t
		}
	}
	delete(rd.files, oldest)
	delete(rd.used, oldest)
}

func (rd *Reader) forgetIdle() {
	for k, t := range rd.used {
		if time.Since(t) > keepIdle {
			delete(rd.files, k)
			delete(rd.used, k)
		}
	}
	for k, v := range rd.still {
		if time.Since(v.at) > keepIdle {
			delete(rd.still, k)
		}
	}
}

// Idle says whether nothing is being read and nothing waits, for tests.
func (rd *Reader) Idle() bool {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	return !rd.doing && len(rd.jobs) == 0
}
