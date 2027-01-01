package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// toSchema10 makes the closed store at dir what 078 left: every call has all its rows.
func toSchema10(t testing.TB, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{
		`DROP TRIGGER events_shared`,
		`INSERT INTO events SELECT s.request_id, e.seq, e.kind, e.schema_version, e.principal_id, e.source, e.partial,
			e.content_hash, e.tool_call_id, e.payload FROM event_shares s JOIN events e ON e.request_id = s.source AND e.seq BETWEEN 1 AND s.up_to`,
		`DROP TABLE event_shares`,
		`ALTER TABLE prune_state DROP COLUMN rewrite`,
		`PRAGMA user_version = 10`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// wantList is what Events must give for a call stored with evs.
func wantList(id string, evs []core.StoredEvent) []store.EventRow {
	out := make([]store.EventRow, len(evs))
	for i, e := range evs {
		out[i] = store.EventRow{RequestID: id, Seq: e.Seq, Kind: string(e.Kind), SchemaVersion: core.SchemaVersion,
			PrincipalID: core.PrincipalLocal, Source: string(e.Source), Partial: e.Partial,
			ContentHash: e.ContentHash, ToolCallID: e.ToolCallID, Payload: e.Payload}
	}
	return out
}

// sameList checks every column and the order of a call's rows.
func sameList(t testing.TB, r *store.Reader, id string, want []store.EventRow) {
	t.Helper()
	got, err := r.Events(id)
	if err != nil {
		t.Fatalf("Events(%s): %v", id, err)
	}
	if len(got) != len(want) {
		t.Fatalf("Events(%s) has %d rows, want %d", id, len(got), len(want))
	}
	for i := range got {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("Events(%s) row %d:\n got %+v\nwant %+v", id, i, got[i], want[i])
		}
	}
}

// saveList stores the parse of a call that is there already.
func saveList(t testing.TB, s *store.Store, id string, evs []core.Event) []store.EventRow {
	t.Helper()
	stored, contents, err := core.Canonicalize(evs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveParse(t.Context(), id, core.PrincipalLocal, core.ParseOK, stored, contents); err != nil {
		t.Fatal(err)
	}
	return wantList(id, stored)
}

// talker stores calls of made-up conversations and remembers the list of each.
type talker struct {
	t     *testing.T
	s     *store.Store
	n     int
	want  map[string][]store.EventRow
	order []string
}

func newTalker(t *testing.T, s *store.Store) *talker {
	return &talker{t: t, s: s, want: map[string][]store.EventRow{}}
}

func newConvo(id string, seed uint64, turns int) *convo {
	c := &convo{rng: rand.New(rand.NewPCG(seed, 79)), id: id, small: seed%4 != 1}
	for range turns {
		c.turn()
	}
	return c
}

// turnAt is the start of the turn at or before place i of the history.
func (c *convo) turnAt(i int) int {
	for ; i > 0 && (c.history[i].Message == nil || !strings.HasPrefix(c.history[i].Message.Role, "assistant")); i-- {
	}
	return i
}

// say stores the next call of c, one turn longer, with its last message marked.
func (k *talker) say(key string, at time.Time, c *convo) string {
	k.t.Helper()
	c.turn()
	evs := c.call(json.RawMessage(`"system"`), json.RawMessage(`[{"name":"Bash"}]`))
	return k.save(key, at, edited(evs, len(evs)-3))
}

func (k *talker) save(key string, at time.Time, evs []core.Event) string {
	k.t.Helper()
	k.n++
	id := fmt.Sprintf("k%04d", k.n)
	send(k.t, k.s, id, key, at, []byte("request "+id))
	k.want[id] = saveList(k.t, k.s, id, evs)
	k.order = append(k.order, id)
	return id
}

// check compares every call that is still there; it returns how many are.
func (k *talker) check(dir string) int {
	k.t.Helper()
	r := openReader(k.t, dir)
	n := 0
	for _, id := range k.order {
		if _, err := r.Exchange(id); errors.Is(err, store.ErrNotFound) {
			continue
		}
		n++
		sameList(k.t, r, id, k.want[id])
	}
	return n
}

// sourceOf is the call that id shares from, and its last shared row; "" for a full list.
func sourceOf(t *testing.T, db *sql.DB, id string) (source string, upTo int) {
	t.Helper()
	err := db.QueryRow(`SELECT source, up_to FROM event_shares WHERE request_id = ?`, id).Scan(&source, &upTo)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return source, upTo
}

// everyKind stores the kinds of calls a store has: a long session with subagents, a compacted
// and an edited conversation, a retry, calls cut short, short calls, calls of no session, a
// call with no events, and two sessions with the same messages.
func everyKind(k *talker) {
	at := pruneNow.Add(-2 * time.Hour)
	tick := func() time.Time { at = at.Add(time.Second); return at }
	main, sub := newConvo("main", 1, 4), newConvo("sub", 2, 6)
	for i := range 11 {
		k.say("s1", tick(), main)
		if i > 3 && i%2 == 0 {
			k.say("s1", tick(), sub)
		}
	}
	main.history = main.history[main.turnAt(len(main.history)*2/3):] // compacted: it starts anew
	for range 3 {
		k.say("s1", tick(), main)
	}
	main.history = edited(main.history, len(main.history)/2)
	k.say("s1", tick(), main)
	evs := main.call(json.RawMessage(`"system"`), nil)
	k.save("s1", tick(), evs)
	k.save("s1", tick(), evs)
	k.save("s1", tick(), evs[:len(evs)-2]) // no answer
	cut := slices.Clone(evs)
	cut[len(cut)-2].Partial = true
	k.save("s1", tick(), cut)
	k.save("s1", tick(), evs[:1])
	k.save("s2", tick(), evs)
	for range 2 {
		k.say("s2", tick(), main)
		k.say("", tick(), main)
	}
	send(k.t, k.s, fmt.Sprintf("unparsed%d", k.n), "s1", tick(), []byte("x"))
}

// Rule 1 (R1): Events gives every column of every row in the same order as they were stored,
// whether the call shares or not, with the digests in memory and without, and so do the reads
// that take only the call's own rows.
func TestListsRule1_EventsAreTheSame(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	k := newTalker(t, s)
	everyKind(k)
	s.ForgetListsForTest()
	more := newConvo("more", 3, 6)
	for i := range 6 {
		k.say("s3", pruneNow.Add(time.Duration(i)*time.Second), more)
		s.ForgetListsForTest()
	}
	db := rawDB(t, dir)
	if n := k.check(dir); n != len(k.order) {
		t.Errorf("%d of %d calls are there", n, len(k.order))
	}
	shares := count(t, db, `SELECT COUNT(*) FROM event_shares`)
	if shares < len(k.order)/2 {
		t.Errorf("%d of %d calls share", shares, len(k.order))
	}
	if n := count(t, db, `SELECT COUNT(*) FROM event_shares s JOIN exchanges a ON a.request_id = s.request_id
		JOIN exchanges b ON b.request_id = s.source WHERE a.session_key IS NOT b.session_key OR b.started_at > a.started_at`); n != 0 {
		t.Errorf("%d calls share with another session or a later call", n)
	}
	assertConsistent(t, dir, db)

	r := openReader(t, dir).WithContext(t.Context())
	between, err := r.CallEventsBetween(0, 1<<62, func([]byte) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range k.want {
		var own []store.EventRow
		for _, e := range want {
			if e.Kind == "request" || e.Kind == "usage" {
				own = append(own, store.EventRow{RequestID: id, Seq: e.Seq, Kind: e.Kind, Partial: e.Partial, Payload: e.Payload})
			}
		}
		if got, err := r.CallEvents(id); err != nil || !reflect.DeepEqual(got, own) {
			t.Errorf("CallEvents(%s) = %v, %v; want %v", id, got, err, own)
		}
		if got := between[id]; !reflect.DeepEqual(got, own) {
			t.Errorf("CallEventsBetween has %v for %s, want %v", got, id, own)
		}
	}
}

// The tools of a session are the same, in the same order, as when every call has its own rows:
// also when the first copy is one that an earlier call shares.
func TestLists_CapturedTools(t *testing.T) {
	t.Parallel()
	dir, _ := oldStore79(t, 11)
	tools := func() []store.CapturedTool {
		out, err := openReader(t, dir).WithContext(t.Context()).CapturedTools(store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "s1"})
		if err != nil || len(out) < 10 {
			t.Fatalf("%d tools, %v", len(out), err)
		}
		return out
	}
	// The full lists are made the latest calls, so their sharers have the first copies.
	db := rawDB(t, dir)
	for _, q := range []string{``, `UPDATE exchanges SET started_at = started_at + 1000000000000, ended_at = ended_at + 1000000000000
		WHERE request_id IN (SELECT source FROM event_shares)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
		shared := tools()
		full := t.TempDir()
		if _, err := db.Exec(`VACUUM INTO ?`, filepath.Join(full, store.DBName)); err != nil {
			t.Fatal(err)
		}
		toSchema10(t, full)
		fdb := rawDB(t, full)
		if _, err := fdb.Exec(`CREATE TABLE event_shares (request_id TEXT, source TEXT, up_to INTEGER); PRAGMA user_version = ` + strconv.Itoa(store.MigrationCountForTest())); err != nil {
			t.Fatal(err)
		}
		was, err := openReader(t, full).WithContext(t.Context()).CapturedTools(store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "s1"})
		if err != nil || !reflect.DeepEqual(shared, was) {
			t.Errorf("tools differ from those of full lists: %v\n%v\n%v", err, shared, was)
		}
	}
}

// AC1, AC4: when a full list is stored.
func TestLists_WhenAFullListIsStored(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	k := newTalker(t, s)
	db := rawDB(t, dir)
	at := pruneNow
	tick := func() time.Time { at = at.Add(time.Second); return at }
	c := newConvo("c", 5, 8)
	first := k.say("s", tick(), c)
	second := k.say("s", tick(), c)
	if src, _ := sourceOf(t, db, second); src != first {
		t.Fatalf("the second call shares from %q, want %s", src, first)
	}
	// The own rows add up: a new full list comes before they are more than the list and a call.
	var fulls []string
	for range 20 {
		id := k.say("s", tick(), c)
		if src, _ := sourceOf(t, db, id); src == "" {
			fulls = append(fulls, id)
		}
	}
	if len(fulls) < 2 || len(fulls) > 10 {
		t.Errorf("%d full lists in 20 calls", len(fulls))
	}
	for _, id := range append(fulls, first) {
		n := count(t, db, `SELECT COUNT(*) FROM events WHERE request_id IN (SELECT request_id FROM event_shares WHERE source = ?)`, id)
		if max := 2 * len(k.want[id]); n > max {
			t.Errorf("the calls on %s have %d rows of their own for its %d", id, n, len(k.want[id]))
		}
	}
	// Less than half of the rows are shared.
	half := newConvo("half", 6, 20)
	k.say("half", tick(), half)
	for range 30 {
		half.turn()
	}
	if src, _ := sourceOf(t, db, k.say("half", tick(), half)); src != "" {
		t.Error("a call shares less than half of its rows")
	}
	// No session.
	loose := newConvo("loose", 7, 20)
	k.say("", tick(), loose)
	if src, _ := sourceOf(t, db, k.say("", tick(), loose)); src != "" {
		t.Error("a call with no session shares")
	}
	// A subagent's many lists do not push out the main conversation's.
	main := newConvo("main", 8, 50)
	full := k.say("main", tick(), main)
	for i := range 7 {
		k.say("main", tick(), newConvo(fmt.Sprintf("sub%d", i), uint64(20+i), 4))
		if src, _ := sourceOf(t, db, k.say("main", tick(), main)); src != full {
			t.Fatalf("after %d subagents the main conversation shares from %q, want %s", i+1, src, full)
		}
	}
	k.check(dir)
}

// Rule 2 (R2): the database itself refuses what would break a list.
func TestListsRule2_SharedRowsCannotGo(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	k := newTalker(t, s)
	c := newConvo("c", 5, 20)
	full, short := k.say("s", pruneNow, c), k.say("s", pruneNow.Add(time.Second), c)
	db := rawDB(t, dir)
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if src, _ := sourceOf(t, db, short); src != full {
		t.Fatalf("%s shares from %q", short, src)
	}
	for _, q := range []string{
		`DELETE FROM events WHERE request_id = ?`, // as a cleanup of an older gateway does
		`DELETE FROM events WHERE request_id = ? AND seq = 1`,
		`DELETE FROM exchanges WHERE request_id = ?`,
	} {
		if _, err := db.Exec(q, full); err == nil {
			t.Errorf("%s went through for a call that is shared from", q)
		}
	}
	k.check(dir)
}

// Rule 2 (R2): calls stored in any order of time; a cleanup that is stopped at some steps (at
// every one with LLMGW_RANDOM_STEPS); and
// at each moment every call that is shown has its whole list.
func TestListsRule2_CleanupKeepsEveryListWhole(t *testing.T) {
	t.Parallel()
	fast(t)
	stop := errors.New("stop")
	// Two stores, their calls stored in another order of time each; equal times as well.
	for seed := range uint64(2) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			cleanupAtEveryStop(t, seed, stop)
		})
	}
}

func cleanupAtEveryStop(t *testing.T, seed uint64, stop error) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	made, madeOld, kept := newTalker(t, s), newConvo("old", 6, 8), newConvo("kept", 7, 8)
	rng := rand.New(rand.NewPCG(seed, 1))
	for i := range 7 {
		made.say("old", daysAgo(50).Add(time.Duration(rng.IntN(5)-i%3)*time.Second), madeOld)
		made.say("kept", daysAgo(50).Add(time.Duration(i)*time.Second), kept)
	}
	made.say("kept", daysAgo(1), kept)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files := readTree(t, dir)
	every := 18
	if os.Getenv("LLMGW_RANDOM_STEPS") != "" { // the long run
		every = 2
	}
	for at := every / 2 * int(seed); ; at += every { // together the two stop at many different steps
		dir := t.TempDir()
		writeTree(t, dir, files)
		s, _ := open(t, dir)
		k := &talker{t: t, s: s, n: made.n, want: maps.Clone(made.want), order: slices.Clone(made.order)}
		old := madeOld.fork("old")
		left, stopped := at, false
		s.SetPruneStepForTest(func(string) error {
			if left--; left < 0 {
				stopped = true
				return stop
			}
			return nil
		})
		_, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
		if err != nil && !errors.Is(err, stop) {
			t.Fatal(err)
		}
		s.SetPruneStepForTest(nil)
		k.check(dir)
		db := rawDB(t, dir)
		if hidden := count(t, db, `SELECT COUNT(*) FROM prune_marks`) > 0; hidden && at%2 == 0 {
			// The session goes on meanwhile: its new calls share nothing that is going.
			id := k.say("old", daysAgo(0.1), old)
			if src, _ := sourceOf(t, db, id); src != "" {
				t.Fatalf("stop %d: a new call shares from %s, which is being deleted", at, src)
			}
			k.say("old", daysAgo(0.05), old)
		}
		prune(t, s, 30)
		n := k.check(dir)
		if n < 8 || n > 10 {
			t.Errorf("stop %d: %d calls left", at, n)
		}
		assertConsistent(t, dir, db)
		assertNoTrash(t, dir, db)
		_ = s.Close()
		if !stopped {
			if at == 0 { // how many there are depends on the speed of the machine
				t.Error("the cleanup was never stopped")
			}
			return
		}
	}
}

// Rule 2 (R2): should a call that stays share from one that goes, it gets its own rows first,
// and the cleanup ends. Recording makes no such case, so the rows are changed by hand.
func TestListsRule2_ACallThatStaysKeepsItsRows(t *testing.T) {
	t.Parallel()
	fast(t)
	for name, change := range map[string]string{
		"session": `UPDATE exchanges SET session_key = 'other', started_at = started_at + 4000000000000000, ended_at = ended_at + 4000000000000000 WHERE request_id IN (?, ?)`,
		"loose":   `UPDATE exchanges SET session_key = NULL, ended_at = ended_at + 4000000000000000 WHERE request_id IN (?, ?)`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := open(t, dir)
			k := newTalker(t, s)
			c := newConvo("c", 5, 20)
			for i := range 4 {
				k.say("s", daysAgo(50).Add(time.Duration(i)*time.Second), c)
			}
			db := rawDB(t, dir)
			if name == "loose" {
				if _, err := db.Exec(`UPDATE exchanges SET session_key = NULL`); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(change, "k0003", "k0004"); err != nil {
				t.Fatal(err)
			}
			prune(t, s, 30)
			if n := k.check(dir); n != 2 {
				t.Errorf("%d calls left, want the 2 that were changed", n)
			}
			if n := count(t, db, `SELECT COUNT(*) FROM event_shares`); n != 0 {
				t.Errorf("%d shares left", n)
			}
			assertConsistent(t, dir, db)
			assertNoTrash(t, dir, db)
		})
	}
}

// Recording and a cleanup in the same session at once: every new call has its whole list. The
// second store stands for another program, such as the prune command. The cleanups keep their
// pauses, which let the others have the lock,
// so the test does not run beside those that take the pauses out.
func TestLists_RecordedDuringACleanup(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	other, _ := open(t, dir)
	k := newTalker(t, s)
	var talks []*convo
	for i := range 4 {
		c := newConvo(fmt.Sprintf("c%d", i), uint64(i), 6)
		talks = append(talks, c)
		for n := range 8 {
			k.say(fmt.Sprintf("s%d", i), daysAgo(50).Add(time.Duration(n)*time.Second), c)
		}
	}
	done := make(chan error, 2)
	for _, st := range []*store.Store{s, other} {
		go func() {
			var err error
			for range 15 {
				if _, err = st.Prune(context.Background(), cutoff(t, 30), store.PruneOptions{}); err != nil {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			done <- err
		}()
	}
	for n := range 32 {
		i := n % len(talks)
		k.say(fmt.Sprintf("s%d", i), daysAgo(1).Add(time.Duration(n)*time.Second), talks[i])
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	prune(t, s, 30)
	if n := k.check(dir); n < 32 {
		t.Errorf("%d calls left, and 32 were new", n)
	}
	db := rawDB(t, dir)
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
}

// Rule 5 (R5): the reads seek and do not sort or scan.
func TestListsRule5_ListIsReadByItsKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, _ = open(t, dir)
	rows, err := rawDB(t, dir).Query(`EXPLAIN QUERY PLAN `+store.ListSQLForTest, "x")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, d)
		if strings.Contains(d, "SCAN") || strings.Contains(d, "TEMP B-TREE") {
			t.Errorf("the list is not read by its key: %s", d)
		}
	}
	if len(plan) == 0 {
		t.Error("no plan")
	}
}
