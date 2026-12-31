package sessionfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	// maxFiles is how many files' states stay in memory, and keepIdle for how long after the
	// last read. One that is gone is built again from the file.
	maxFiles = 64
	keepIdle = 30 * time.Minute
	// maxAgentFiles is how many subagent files of one session are looked at.
	maxAgentFiles = 1000
	// restAfter is how long a file must be unchanged to take its last reply as whole when no
	// event says that its turn ended.
	restAfter = time.Minute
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
}

// Event is a stored hook event of a session whose file is to be read.
type Event struct {
	Session store.SessionIdent
	Phase   core.HarnessPhase
	Files   core.HarnessFiles
	// MissedEnd says that events may have been lost since this one, the end of a turn too.
	MissedEnd bool
}

// job is a file waiting to be read. Events of one file that come together are one job.
type job struct {
	path  string
	reply string // the text the file must have before it is read for the last time
	turn  bool   // the turn, or the subagent, has ended: read again until reply is there
	last  bool   // the session has ended: no line comes after this
	rest  bool   // the end of the turn may have been missed: take the last reply once the file rests
	due   time.Time
	until time.Time
	step  time.Duration
	size  int64 // the size at the read before; -1 before the first
	// agents is set once the files of the session's subagents were queued.
	agents bool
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
}

// New starts a reader. Close stops it.
func New(cfg Config) *Reader {
	if cfg.Wait == 0 {
		cfg.Wait = defaultWait
	}
	if cfg.First == 0 {
		cfg.First = defaultFirst
	}
	ctx, cancel := context.WithCancel(context.Background())
	rd := &Reader{cfg: cfg, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1),
		jobs: map[fileKey]*job{}, files: map[fileKey]*file{}, used: map[fileKey]time.Time{}}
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

// Notify asks for the files an event names to be read. It returns at once.
func (rd *Reader) Notify(e Event) {
	if e.Session.Key == "" || e.Files.Session == "" {
		return
	}
	main, agent := fileKey{session: e.Session}, fileKey{e.Session, e.Files.AgentID}
	if e.MissedEnd {
		rd.add(main, job{path: e.Files.Session, rest: true})
	}
	switch e.Phase {
	case core.PhasePreTool:
		return // nothing is new since the event before it
	case core.PhaseAgentEnd:
		rd.add(main, job{path: e.Files.Session})
		if agent.agent != "" {
			rd.add(agent, job{path: e.Files.Agent, reply: e.Files.Reply, turn: true})
		}
	case core.PhaseTurnEnd, core.PhaseTurnFailed:
		rd.add(main, job{path: e.Files.Session, reply: e.Files.Reply, turn: true})
	case core.PhaseSessionEnd:
		rd.add(main, job{path: e.Files.Session, turn: true, last: true})
	default:
		rd.add(main, job{path: e.Files.Session})
		if agent.agent != "" && e.Files.Agent != "" {
			rd.add(agent, job{path: e.Files.Agent})
		}
	}
}

// add queues a read, or joins the one that waits already: the newest path counts, and a turn
// that has ended stays so.
func (rd *Reader) add(key fileKey, j job) {
	now := time.Now()
	j.due, j.until, j.step, j.size = now, now.Add(rd.cfg.Wait), rd.cfg.First, -1
	rd.mu.Lock()
	if old := rd.jobs[key]; old != nil {
		if j.reply == "" {
			j.reply = old.reply
		}
		j.turn, j.last, j.rest = j.turn || old.turn, j.last || old.last, j.rest || old.rest
	}
	rd.jobs[key] = &j
	rd.mu.Unlock()
	select {
	case rd.wake <- struct{}{}:
	default:
	}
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

// again puts a job back unless a newer event has asked for the same file.
func (rd *Reader) again(key fileKey, j *job, after time.Duration) {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	if newer := rd.jobs[key]; newer != nil {
		if newer.reply == "" {
			newer.reply = j.reply
		}
		newer.turn, newer.last, newer.rest = newer.turn || j.turn, newer.last || j.last, newer.rest || j.rest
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

// read does one read of a file and queues the next one when the turn's reply is not there.
func (rd *Reader) read(key fileKey, j *job) {
	defer func() {
		if v := recover(); v != nil {
			logging.LogPanic(rd.cfg.Log, "session file reader panicked", v)
			delete(rd.files, key)
		}
	}()
	rd.forgetIdle()
	more, settled, err := rd.pass(key, j)
	switch {
	case rd.ctx.Err() != nil:
		return
	case errors.Is(err, errOutside):
		rd.refuse(key)
		return
	case err != nil && !errors.Is(err, os.ErrNotExist):
		// Never the path or a line: only what went wrong.
		rd.cfg.Log.Warn("session file not read", zap.String("client", key.session.Client), zap.Error(err))
		rd.later(key, j) // from the stored place
		return
	}
	if more {
		rd.again(key, j, 0) // behind the other files that wait
		return
	}
	if key.agent == "" && (j.turn || j.rest) && !j.agents && err == nil {
		j.agents = true
		rd.agents(key.session, j)
	}
	if j.turn && !settled && rd.later(key, j) {
		return
	}
	if j.rest && err == nil {
		j.turn = false
		rd.again(key, j, restAfter)
	}
}

// later puts a job back after a wait that doubles, as long as its time is not over.
func (rd *Reader) later(key fileKey, j *job) bool {
	if !time.Now().Before(j.until) {
		return false
	}
	after := min(j.step, max(time.Until(j.until), time.Millisecond))
	j.step *= 2
	rd.again(key, j, after)
	return true
}

// agents queues the files of a session's subagents: calls of one that ran while the gateway
// was stopped have no event of their own.
func (rd *Reader) agents(id store.SessionIdent, j *job) {
	paths, err := filepath.Glob(rd.cfg.Format.AgentPattern(j.path))
	if err != nil {
		return
	}
	for _, p := range paths[:min(len(paths), maxAgentFiles)] {
		if agent := rd.cfg.Format.AgentID(p); agent != "" {
			rd.add(fileKey{id, agent}, job{path: p, turn: j.last, last: j.last, rest: j.rest})
		}
	}
}

// pass reads what is new in a file. more says there is more to read at once, and settled that
// the turn's reply was found, or that nothing more is to come.
func (rd *Reader) pass(key fileKey, j *job) (more, settled bool, err error) {
	f, err := openFile(rd.cfg.Roots, j.path, func(real string) bool {
		return rd.cfg.Format.Owns(real, key.session.Key, key.agent)
	})
	if err != nil {
		return false, false, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return false, false, bare(err)
	}
	size := fi.Size()
	if size > maxFile {
		return false, false, errOutside
	}
	st, err := rd.state(rd.ctx, key, f, size)
	if err != nil {
		return false, false, err
	}
	rd.used[key] = time.Now()
	more, err = st.readLines(rd.ctx, f, size)
	if err == nil {
		st.mark, err = markOf(f, st.pos)
	}
	if err != nil {
		delete(rd.files, key) // read again from the stored place
		return false, false, err
	}
	if !more && j.turn {
		seen := st.parser.Seen()
		over, still := !time.Now().Before(j.until), j.size == size
		if j.reply == "" {
			settled = still || over // it stopped growing
		} else {
			settled = st.parser.EndTurn(j.reply)
		}
		// The reply can be written in another way than the event has it: once the file stopped
		// growing, its last call is whole all the same.
		if settled && j.reply == "" || over && (still || j.last) {
			st.parser.Flush()
		}
		// The turn had a reply and the file has none it can be told by.
		st.silent = over && !settled && j.reply != "" && seen.Calls == 0 && seen.Lines > 0
		j.size = size
	}
	if !more && j.rest && time.Since(fi.ModTime()) >= restAfter {
		st.parser.Flush()
		j.rest = false
	}
	if err := rd.save(rd.ctx, key, st, f); err != nil {
		return false, false, err
	}
	return more, settled, nil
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
}

// Idle says whether nothing is being read and nothing waits, for tests.
func (rd *Reader) Idle() bool {
	rd.mu.Lock()
	defer rd.mu.Unlock()
	return !rd.doing && len(rd.jobs) == 0
}
