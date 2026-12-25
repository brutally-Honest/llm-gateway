package ui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/effects"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// The file history of spec 070 (shapes.md, "Files"). The list and one file's history read only
// the change rows; who made a change is a second request (FilesBy) that builds session views.

const (
	defaultFilesLimit = 100
	maxFilesLimit     = 500
	// MaxFilesByIDs is the most changes one request of GET /api/files/by names.
	MaxFilesByIDs = 50

	// dupNear is how close two records of one change must be when their windows or contents
	// cannot tell: no window start, or a file with no stored content.
	dupNear = 10 * time.Second

	listFiles       = "files"
	listFileHistory = "file_history"
)

// ErrNoFile is a path with no stored file change; ErrBadFilesQuery is a query that cannot be
// answered as asked.
var (
	ErrNoFile        = errors.New("ui: no stored change of that path")
	ErrBadFilesQuery = errors.New("ui: bad files query")
)

// FilesQuery asks for the files changed since a time whose path holds Q.
type FilesQuery struct {
	Since time.Time
	Q     string
	Limit int // 0 is the default
	After string
}

// FileRow is one changed file.
type FileRow struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	Folder     string `json:"folder"`
	Changes    int    `json:"changes"`
	Sessions   int    `json:"sessions"`
	LastAt     string `json:"last_at"`
	LastChange string `json:"last_change"`

	lastNS int64
}

// FilesPage is one page of changed files, newest change first.
type FilesPage struct {
	Since     string    `json:"since"`
	Items     []FileRow `json:"items"`
	Total     int       `json:"total"`
	NextAfter *string   `json:"next_after"`
}

// FileHistoryQuery asks for one file's changes; a zero Since is all of them.
type FileHistoryQuery struct {
	Path  string
	Since time.Time
	Limit int
	After string
}

// FileChange is one change of a file.
type FileChange struct {
	EffectID  int64   `json:"effect_id"`
	At        string  `json:"at"`
	Change    string  `json:"change"`
	Size      *int64  `json:"size"` // null for a deleted file
	HasDiff   bool    `json:"has_diff"`
	HasCopy   bool    `json:"has_copy"`
	SessionID string  `json:"session_id"`
	AlsoIDs   []int64 `json:"also_ids,omitempty"`
}

// FileHistory is one page of a file's changes, newest first.
type FileHistory struct {
	Path      string       `json:"path"`
	Folder    string       `json:"folder"`
	Name      string       `json:"name"`
	Items     []FileChange `json:"items"`
	NextAfter *string      `json:"next_after"`
}

// FilesByQuery asks who made some changes of one file.
type FilesByQuery struct {
	Path string
	IDs  []int64
}

// BySession names the session credited with a change.
type BySession struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// ByRef names a subagent or a tool call.
type ByRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FileBy is who made one change.
type FileBy struct {
	EffectID int64     `json:"effect_id"` // as asked
	CreditID int64     `json:"credit_id"` // the record of the session whose tool made it
	Label    string    `json:"label"`
	Session  BySession `json:"session"`
	Turn     int       `json:"turn,omitempty"`
	Agent    *ByRef    `json:"agent,omitempty"`
	Tool     *ByRef    `json:"tool,omitempty"`
	Added    int       `json:"added"`
	Removed  int       `json:"removed"`
	Lines    bool      `json:"lines"`
	HasDiff  bool      `json:"has_diff"` // CreditID has a diff, the one the counts are of
}

// FilesBy is the answer to a FilesByQuery, in the order asked. An id that is no change of the
// file is left out.
type FilesBy struct {
	Items []FileBy `json:"items"`
	// Pending are the ids not answered because building their sessions' views would have run
	// past the request's deadline; ask for them again.
	Pending []int64 `json:"pending,omitempty"`
}

// fileEvent is one change of a file: its first record and the same change as other sessions of
// the folder recorded it. All are oldest first.
type fileEvent []store.FileChangeRow

// groupFileChanges folds the rows, ordered by root, path and time, into changes. A row is the
// same change as the one before it in that folder when it is of another session, left the same
// file behind (deleted or not, content and size) and was seen by a checkpoint that had started
// looking before the first record's one finished: a session that was idle records the change
// late, but its window covers it. A created and a modified record can be one change: an idle
// session sees only that the file is new to it.
func groupFileChanges(rows []store.FileChangeRow) []fileEvent {
	var out []fileEvent
	for _, r := range rows {
		if n := len(out); n > 0 && sameChange(out[n-1], r) {
			out[n-1] = append(out[n-1], r)
			continue
		}
		out = append(out, fileEvent{r})
	}
	return out
}

func sameChange(ev fileEvent, r store.FileChangeRow) bool {
	first := ev[0]
	deleted := r.Change == string(core.FileDeleted)
	if first.Root != r.Root || first.Path != r.Path || (first.Change == string(core.FileDeleted)) != deleted ||
		first.AfterHash != r.AfterHash || first.Size != r.Size {
		return false
	}
	if slices.ContainsFunc(ev, func(o store.FileChangeRow) bool {
		return o.Principal == r.Principal && o.Client == r.Client && o.SessionKey == r.SessionKey
	}) {
		return false
	}
	// with no stored content (binary, too big) two different versions of one size look alike
	if r.WindowFrom == 0 || (!deleted && r.AfterHash == "") {
		return r.At-first.At <= int64(dupNear)
	}
	return r.WindowFrom <= max(first.At, first.WindowTo)
}

// shown is the record a change is described by: the one with an earlier version whose session
// looked at the file last before the change, so that its diff holds this change alone. A record
// that spans more than the first one does not describe it.
func (ev fileEvent) shown() store.FileChangeRow {
	best := ev[0]
	for _, r := range ev[1:] {
		if rowHasDiff(r) && (r.WindowFrom > best.WindowFrom || r.WindowFrom == best.WindowFrom && !rowHasDiff(best)) {
			best = r
		}
	}
	return best
}

func rowHasDiff(r store.FileChangeRow) bool {
	return hasDiff(store.EffectRow{Kind: string(core.EffectFileChange), Change: r.Change, AfterHash: r.AfterHash, BeforeHash: r.BeforeHash})
}

func changeSessionID(r store.FileChangeRow) string {
	return sessionID(store.SessionRow{PrincipalID: r.Principal, Client: r.Client, SessionKey: r.SessionKey})
}

// filePlace is a path's name and its folder as the page shows it.
func filePlace(path, home string) (name, folder string) {
	dir := filepath.Dir(path)
	if h := strings.TrimSuffix(home, "/"); h != "" {
		if dir == h {
			dir = "~"
		} else if rel, ok := strings.CutPrefix(dir, h+"/"); ok {
			dir = "~/" + rel
		}
	}
	return filepath.Base(path), dir
}

// pageLimit is n bounded to the file lists' limits; 0 is the default.
func pageLimit(n int) int {
	if n <= 0 {
		return defaultFilesLimit
	}
	return min(n, maxFilesLimit)
}

// Files lists the files changed since q.Since whose path holds q.Q, as typed, in any letter case.
func (d Deps) Files(ctx context.Context, q FilesQuery) (FilesPage, error) {
	after, err := filesAfter(q.After, listFiles)
	if err != nil {
		return FilesPage{}, err
	}
	var since int64 // a zero Since is everything
	if !q.Since.IsZero() {
		since = q.Since.UnixNano()
	}
	rows, err := d.Reader.WithContext(ctx).FileChanges(since)
	if err != nil {
		return FilesPage{}, err
	}
	home, _ := os.UserHomeDir()
	needle := q.Q
	if rest, ok := strings.CutPrefix(needle, "~/"); ok && home != "" {
		needle = strings.TrimSuffix(home, "/") + "/" + rest
	}
	needle = strings.ToLower(needle)
	byPath := map[string]*FileRow{}
	sessions := map[string]map[string]bool{}
	for _, ev := range groupFileChanges(rows) {
		first := ev[0]
		if first.At < since || !strings.Contains(strings.ToLower(first.Path), needle) {
			continue
		}
		f := byPath[first.Path]
		if f == nil {
			f = &FileRow{Path: first.Path}
			f.Name, f.Folder = filePlace(first.Path, home)
			byPath[first.Path], sessions[first.Path] = f, map[string]bool{}
		}
		f.Changes++
		for _, r := range ev {
			sessions[first.Path][changeSessionID(r)] = true
		}
		if first.At >= f.lastNS {
			f.lastNS, f.LastAt, f.LastChange = first.At, nsTime(first.At), ev.shown().Change
		}
	}
	all := make([]FileRow, 0, len(byPath))
	for path, f := range byPath {
		f.Sessions = len(sessions[path])
		all = append(all, *f)
	}
	order := func(a, b FileRow) int { return cmp.Or(cmp.Compare(b.lastNS, a.lastNS), cmp.Compare(a.Path, b.Path)) }
	slices.SortFunc(all, order)
	page := FilesPage{Since: sinceText(q.Since), Items: []FileRow{}, Total: len(all)}
	if after != nil {
		last := FileRow{lastNS: after.At, Path: after.Key}
		i := 0
		for i < len(all) && order(all[i], last) <= 0 {
			i++
		}
		all = all[i:]
	}
	if n := pageLimit(q.Limit); len(all) > n {
		all = all[:n]
		next := encodeAfter(afterToken{List: listFiles, At: all[n-1].lastNS, Key: all[n-1].Path})
		page.NextAfter = &next
	}
	page.Items = append(page.Items, all...)
	return page, nil
}

// filesAfter decodes an after value of list; nil when there is none.
func filesAfter(s, list string) (*afterToken, error) {
	if s == "" {
		return nil, nil
	}
	t, ok := decodeAfter(s, list)
	if !ok {
		return nil, ErrBadFilesQuery
	}
	return &t, nil
}

// fileEvents are the changes of the file at path; ErrNoFile when none is stored.
func (d Deps) fileEvents(ctx context.Context, path string) ([]fileEvent, error) {
	rows, err := d.Reader.WithContext(ctx).FileChangesOfPath(path)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNoFile
	}
	return groupFileChanges(rows), nil
}

// FileHistory lists the changes of one file, newest first.
func (d Deps) FileHistory(ctx context.Context, q FileHistoryQuery) (FileHistory, error) {
	after, err := filesAfter(q.After, listFileHistory)
	if err != nil {
		return FileHistory{}, err
	}
	events, err := d.fileEvents(ctx, q.Path)
	if err != nil {
		return FileHistory{}, err
	}
	newest := func(a, b fileEvent) int { return cmp.Or(cmp.Compare(b[0].At, a[0].At), cmp.Compare(b[0].ID, a[0].ID)) }
	slices.SortFunc(events, newest)
	home, _ := os.UserHomeDir()
	out := FileHistory{Path: q.Path, Items: []FileChange{}}
	out.Name, out.Folder = filePlace(q.Path, home)
	var lastAt, lastID int64
	for _, ev := range events {
		e := ev[0]
		if !q.Since.IsZero() && e.At < q.Since.UnixNano() {
			continue
		}
		if after != nil && newest(ev, fileEvent{{At: after.At, ID: after.Row}}) <= 0 {
			continue
		}
		if len(out.Items) == pageLimit(q.Limit) {
			next := encodeAfter(afterToken{List: listFileHistory, At: lastAt, Row: lastID})
			out.NextAfter = &next
			break
		}
		s := ev.shown()
		c := FileChange{EffectID: s.ID, At: nsTime(e.At), Change: s.Change, HasDiff: rowHasDiff(s),
			HasCopy: s.AfterHash != "", SessionID: changeSessionID(s)}
		if e.Change != string(core.FileDeleted) {
			size := e.Size
			c.Size = &size
		}
		for _, o := range ev {
			if o.ID != s.ID {
				c.AlsoIDs = append(c.AlsoIDs, o.ID)
			}
		}
		slices.Sort(c.AlsoIDs)
		out.Items = append(out.Items, c)
		lastAt, lastID = e.At, e.ID
	}
	return out, nil
}

// creditRank orders a session's records of one change by how surely they say its tool made it:
// a tool that writes the file before one that only names it, as cat does.
func creditRank(c creditLine) int {
	switch core.Attribution(c.label) {
	case core.AttrNamed:
		if c.writes {
			return 4
		}
		return 3
	case core.AttrOnlyOne:
		return 2
	case core.AttrSeveral:
		return 1
	}
	return 0
}

// creditLine is what a FilesBy answer takes from one session about one of its changes.
type creditLine struct {
	label          string
	turn           int
	added, removed int
	lines          bool
	// tool is the tool call the change is labelled with: the labels the view was built with,
	// which also name a call the view could place in no turn.
	tool   *effects.ToolRef
	toolAt int64  // when that tool call was first heard of
	agent  *ByRef // the subagent that ran it; nil for the main agent
	writes bool   // that tool writes this file
}

// tooLate reports whether the line's tool call began after another session had already recorded
// the change: such a call cannot have made it, however well its name and its span fit. skew is
// how late a hook may arrive.
func (c creditLine) tooLate(ev fileEvent, skew time.Duration) bool {
	return c.tool != nil && c.toolAt > max(ev[0].At, ev[0].WindowTo)+int64(skew)
}

type sessionCredit struct {
	key   string // the session's view key: its store version
	title string
	lines map[int64]creditLine // by effect id
}

// creditMemoMax is the most sessions and paths whose credits are kept; past it the memo starts again.
const creditMemoMax = 256

type creditKey struct {
	session store.SessionIdent
	path    string
}

// creditMemo keeps the credits of sessions, so that asking who made a change builds no view
// twice and stores none in the caches the open session page lives in.
type creditMemo struct {
	mu sync.Mutex
	m  map[creditKey]*sessionCredit
}

func (m *creditMemo) get(id creditKey, key string) (*sessionCredit, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.m[id]
	if !ok || s.key != key {
		return nil, false
	}
	return s, true
}

func (m *creditMemo) put(id creditKey, s *sessionCredit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil || len(m.m) >= creditMemoMax {
		m.m = map[creditKey]*sessionCredit{}
	}
	m.m[id] = s
}

// viewAt is the memoised view of a session at exactly this key, read without moving it up or
// adding anything.
func (c *ViewCache) viewAt(id store.SessionIdent, key string) (timeline.View, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[id]
	if !ok || el.Value.(*viewEntry).key != key {
		return timeline.View{}, false
	}
	return el.Value.(*viewEntry).view, true
}

// filesByBudget is how long a request with a deadline keeps starting view builds. A variable so
// that a test can lower it.
var filesByBudget = storeTimeout / 2

// errPending is a session whose view cannot be built within this request.
var errPending = errors.New("ui: credit pending")

// creditRun is one FilesBy call's time. Without a deadline (a command) it builds all it needs.
type creditRun struct {
	ctx      context.Context // ends a little before the request's, so there is time to answer
	start    time.Time
	deadline bool
	built    int
	out      bool // the time ran out in a build
}

func newCreditRun(ctx context.Context) (*creditRun, context.CancelFunc) {
	r := &creditRun{ctx: ctx, start: time.Now()}
	end, ok := ctx.Deadline()
	if !ok {
		return r, func() {}
	}
	r.deadline = true
	var cancel context.CancelFunc
	r.ctx, cancel = context.WithDeadline(ctx, end.Add(-time.Until(end)/5))
	return r, cancel
}

// mayBuild says whether another view build may start. The first one always may, so that asking
// again always gets further.
func (r *creditRun) mayBuild() bool {
	if r.out || (r.deadline && r.built > 0 && time.Since(r.start) >= filesByBudget) {
		return false
	}
	r.built++
	return true
}

// unplaced reports whether the view names a tool for a change of path by its label but holds no
// such call: it was built from less than the store holds now.
func unplaced(v timeline.View, path string) bool {
	for _, f := range v.Files.Changed {
		if f.FullPath != path {
			continue
		}
		for _, l := range f.Changes {
			if l.Tool == "" && (l.Label == string(core.AttrNamed) || l.Label == string(core.AttrOnlyOne)) {
				return true
			}
		}
	}
	return false
}

// creditOf reads one session's credits from the view the session page shows. It uses a view or
// a timeline build that is cached at the session's current version, and stores neither.
func (d Deps) creditOf(ctx context.Context, run *creditRun, memo *creditMemo, who sessIdent, path string) (*sessionCredit, error) {
	ident := store.SessionIdent{Principal: who.principal, Client: who.client, Key: who.name}
	c := d.Reader.WithContext(ctx)
	vers, err := c.SessionVersions([]store.SessionIdent{ident})
	if err != nil {
		return nil, err
	}
	evs, err := c.EffectVersions([]store.SessionIdent{ident})
	if err != nil {
		return nil, err
	}
	ver := vers[ident]
	key := viewKeyOf(ver, evs[ident])
	if s, ok := memo.get(creditKey{ident, path}, key); ok {
		return s, nil
	}
	if ver.ExCount == 0 && ver.HookCount == 0 { // only effects are left of it
		return &sessionCredit{}, nil
	}
	v, found := d.Views.viewAt(ident, key)
	if !found && d.Disk != nil {
		var e *viewEntry
		if e, found = d.Disk.GetView(ctx, ident, key, d.now()); found {
			v = e.view
		}
	}
	// a cached view that cannot place a labelled call is built again, once
	stale := found && unplaced(v, path)
	degraded := false
	if !found || stale {
		if !run.mayBuild() {
			return nil, errPending
		}
		v, degraded, err = d.buildUncached(d.Reader.WithContext(run.ctx), who, ver, key, stale)
		if run.ctx.Err() != nil && (err != nil || degraded) {
			run.out = true
			return nil, errPending
		}
		if err != nil {
			return nil, err
		}
	}
	s, err := d.readCredit(c, who, v, path)
	if err != nil {
		return nil, err
	}
	s.key = key
	if !degraded {
		memo.put(creditKey{ident, path}, s)
	}
	return s, nil
}

// buildUncached builds a session's view and keeps it nowhere. It takes the timeline build the
// cache holds at ver, unless fresh is set.
func (d Deps) buildUncached(c *store.CtxReader, who sessIdent, ver store.Version, key string, fresh bool) (timeline.View, bool, error) {
	ident := store.SessionIdent{Principal: who.principal, Client: who.client, Key: who.name}
	var bs builtSession
	cached, ok := d.Timelines.peek(ident)
	if ok && !fresh && cached.ver == ver {
		bs = cached.bs
	} else {
		var err error
		if bs, err = buildSessionFn(c, who, d.Rules[who.client], d.viewSettings().buildOptions()); err != nil {
			return timeline.View{}, false, err
		}
	}
	hooks, err := c.HookEvents(who.principal, who.client, who.name)
	if err != nil {
		return timeline.View{}, false, err
	}
	active := isActive(lastActivity(bs, hooks), endOnlyHooks(bs, hooks), d.now())
	v, degraded, _, err := d.viewSettings().sessionViewPartial(c, who, bs, hooks, active, key)
	return v, degraded, err
}

// readCredit takes from a session's view and hooks what FilesBy answers with about path.
func (d Deps) readCredit(c *store.CtxReader, who sessIdent, v timeline.View, path string) (*sessionCredit, error) {
	s := &sessionCredit{title: v.Overview.Title, lines: map[int64]creditLine{}}
	for _, f := range v.Files.Changed {
		if f.FullPath != path {
			continue
		}
		for _, l := range f.Changes {
			line := creditLine{label: l.Label, turn: l.Turn}
			if l.Added >= 0 {
				line.added, line.removed, line.lines = l.Added, l.Removed, true
			}
			s.lines[l.ID] = line
		}
	}
	hooks, err := c.HookEvents(who.principal, who.client, who.name)
	if err != nil {
		return nil, err
	}
	rows, err := c.SessionFileEffects(store.SessionIdent{Principal: who.principal, Client: who.client, Key: who.name}, path)
	if err != nil {
		return nil, err
	}
	rules, _ := d.Rules[who.client].(core.EffectRules)
	agents := v.ToolAgents()
	for i, a := range d.attribute(c, who.client, hooks, rows) {
		line, ok := s.lines[rows[i].ID]
		if !ok || a.Tool == nil {
			continue
		}
		line.tool, line.agent = a.Tool, agentOf(agents, *a.Tool)
		for _, h := range hooks {
			if h.ToolUseID == a.Tool.ID && (line.toolAt == 0 || h.ReceivedAt < line.toolAt) {
				line.toolAt = h.ReceivedAt
			}
		}
		line.writes = rules != nil && toolWrites(c, rules, hooks, *a.Tool, rows[i].Path)
		s.lines[rows[i].ID] = line
	}
	return s, nil
}

// toolWrites reports whether the tool call's input names path as a file it writes.
func toolWrites(c *store.CtxReader, rules core.EffectRules, hooks []store.HookRow, t effects.ToolRef, path string) bool {
	for _, h := range hooks {
		if h.ToolUseID != t.ID || h.InputHash == "" {
			continue
		}
		input, err := c.Content(h.InputHash)
		if err != nil {
			continue
		}
		for _, p := range rules.WritePaths(t.Name, input) {
			if !filepath.IsAbs(p) {
				p = filepath.Join(h.WorkDir, p)
			}
			if filepath.Clean(p) == path {
				return true
			}
		}
	}
	return false
}

// agentOf is the subagent that ran a tool call, named as the session's view names it, or nil
// for the main agent. A tool call the view does not have is named by its hook's agent id.
func agentOf(agents map[string]timeline.AgentRef, t effects.ToolRef) *ByRef {
	if a, ok := agents[t.ID]; ok {
		return &ByRef{ID: a.ID, Name: a.Name}
	}
	if t.AgentID == "" {
		return nil
	}
	return &ByRef{ID: t.AgentID, Name: "Subagent " + t.AgentID[:min(4, len(t.AgentID))]}
}

// FilesBy says who made some changes of one file. A change two sessions recorded is credited
// to the session whose tool made it: the record with the surest label, else the first one.
func (d Deps) FilesBy(ctx context.Context, q FilesByQuery) (FilesBy, error) {
	return d.filesBy(ctx, q, &creditMemo{})
}

func (d Deps) filesBy(ctx context.Context, q FilesByQuery, memo *creditMemo) (FilesBy, error) {
	if len(q.IDs) == 0 {
		return FilesBy{}, ErrBadFilesQuery
	}
	run, cancel := newCreditRun(ctx)
	defer cancel()
	events, err := d.fileEvents(ctx, q.Path)
	if err != nil {
		return FilesBy{}, err
	}
	of := map[int64]fileEvent{}
	for _, ev := range events {
		for _, r := range ev {
			of[r.ID] = ev
		}
	}
	seen := map[sessIdent]*sessionCredit{} // nil for a session left pending
	out := FilesBy{Items: []FileBy{}}
	for _, id := range q.IDs {
		var best FileBy
		rank, pending := -1, false
		for _, r := range of[id] {
			who := sessIdent{r.Principal, r.Client, r.SessionKey}
			s, ok := seen[who]
			if !ok {
				s, err = d.creditOf(ctx, run, memo, who, q.Path)
				if err != nil && !errors.Is(err, errPending) {
					return FilesBy{}, err
				}
				seen[who] = s
			}
			if s == nil {
				pending = true
				continue
			}
			line := s.lines[r.ID]
			sure := creditRank(line)
			if line.tooLate(of[id], d.AttributionSkew) {
				sure = 0
			}
			if sure <= rank {
				continue
			}
			rank = sure
			best = FileBy{EffectID: id, CreditID: r.ID, Label: line.label, Turn: line.turn,
				Session: BySession{ID: changeSessionID(r), Title: s.title},
				Added:   line.added, Removed: line.removed, Lines: line.lines, HasDiff: rowHasDiff(r)}
			if t := line.tool; t != nil {
				best.Tool, best.Agent = &ByRef{ID: t.ID, Name: t.Name}, line.agent
			}
		}
		switch {
		case pending:
			out.Pending = append(out.Pending, id)
		case best.CreditID != 0:
			out.Items = append(out.Items, best)
		}
	}
	return out, nil
}

// FileDiff is the diff of one change, as GET /api/effects/{eid}/diff gives it; ok is false
// when there is none to give.
func (d Deps) FileDiff(ctx context.Context, id int64) (diff string, truncated, ok bool, err error) {
	c := d.Reader.WithContext(ctx)
	e, err := c.Effect(id)
	if errors.Is(err, store.ErrNotFound) {
		return "", false, false, nil
	}
	if err != nil || !hasDiff(e) {
		return "", false, false, err
	}
	var before, after []byte
	before, err = c.Content(e.BeforeHash)
	if err == nil && e.AfterHash != "" {
		after, err = c.Content(e.AfterHash)
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrContentUnavailable) {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	diff, truncated = effects.Diff(string(before), string(after), effects.DiffMaxLines)
	return diff, truncated, true, nil
}

// mountFiles mounts the file history routes of spec 070.
func mountFiles(api chi.Router, d Deps) {
	api.Get("/files", d.getFiles)
	api.Get("/files/history", d.getFileHistory)
	memo := &creditMemo{}
	api.Get("/files/by", func(w http.ResponseWriter, r *http.Request) { d.getFilesBy(w, r, memo) })
}

// writeFilesErr answers a failed file read.
func writeFilesErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNoFile):
		writeErr(w, http.StatusNotFound, "file_not_found", "no stored change of that path")
	case errors.Is(err, ErrBadFilesQuery):
		writeErr(w, http.StatusBadRequest, "bad_request", "after or ids is not usable")
	default:
		writeStoreErr(w, err)
	}
}

// filesParams reads ?since= and ?limit= of the two lists; since may be absent only when
// optional is set.
func filesParams(w http.ResponseWriter, r *http.Request, optional bool) (since time.Time, limit int, ok bool) {
	limit, ok = parseLimit(r, defaultFilesLimit, maxFilesLimit)
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_request", "limit must be a positive integer")
		return time.Time{}, 0, false
	}
	if optional && !r.URL.Query().Has("since") {
		return time.Time{}, limit, true
	}
	since, err := ParseSince(r.URL.Query().Get("since"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "since must be "+err.Error())
		return time.Time{}, 0, false
	}
	return since, limit, true
}

func (d Deps) getFiles(w http.ResponseWriter, r *http.Request) {
	since, limit, ok := filesParams(w, r, false)
	if !ok {
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	q := r.URL.Query()
	page, err := d.Files(ctx, FilesQuery{Since: since, Q: q.Get("q"), Limit: limit, After: q.Get("after")})
	if err != nil {
		writeFilesErr(w, err)
		return
	}
	writeJSON(w, page)
}

func (d Deps) getFileHistory(w http.ResponseWriter, r *http.Request) {
	since, limit, ok := filesParams(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	q := r.URL.Query()
	h, err := d.FileHistory(ctx, FileHistoryQuery{Path: q.Get("path"), Since: since, Limit: limit, After: q.Get("after")})
	if err != nil {
		writeFilesErr(w, err)
		return
	}
	writeJSON(w, h)
}

func (d Deps) getFilesBy(w http.ResponseWriter, r *http.Request, memo *creditMemo) {
	var ids []int64
	for _, s := range strings.Split(r.URL.Query().Get("ids"), ",") {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, http.StatusBadRequest, "bad_request", "ids must be effect ids, separated by commas")
			return
		}
		ids = append(ids, id)
	}
	if len(ids) > MaxFilesByIDs {
		writeFilesErr(w, ErrBadFilesQuery)
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	by, err := d.filesBy(ctx, FilesByQuery{Path: r.URL.Query().Get("path"), IDs: ids}, memo)
	if err != nil {
		writeFilesErr(w, err)
		return
	}
	writeJSON(w, by)
}
