package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The tests here come from the review of spec 079: each tries to give a call another call's rows.

// failParse makes the end of every SaveParse fail, so it is rolled back, until restore is called.
func failParse(t *testing.T, db *sql.DB) (restore func()) {
	t.Helper()
	exec := func(q string) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER boom BEFORE INSERT ON event_content WHEN NEW.hash = '' BEGIN SELECT RAISE(ABORT, 'boom'); END`)
	return func() { exec(`DROP TRIGGER boom`) }
}

// Rule 1 (R1): what a rolled back try left in memory is not used for the call as it was stored
// later, by this program or by another.
func TestLists_RolledBackTryIsForgotten(t *testing.T) {
	t.Parallel()
	fast(t)
	for _, byAnother := range []bool{false, true} {
		dir := t.TempDir()
		s, _ := open(t, dir)
		other, _ := open(t, dir)
		k := newTalker(t, s)
		db := rawDB(t, dir)
		evs := newConvo("c", 5, 6).call(json.RawMessage(`"system"`), nil)
		send(t, s, "a", "s", pruneNow, []byte("a"))
		rows, contents, err := core.Canonicalize(evs, nil)
		if err != nil {
			t.Fatal(err)
		}
		restore := failParse(t, db)
		if err := s.SaveParse(t.Context(), "a", core.PrincipalLocal, core.ParseOK, rows, contents); err == nil {
			t.Fatal("the first try went through")
		}
		restore()
		second := s
		if byAnother {
			second = other
		}
		k.want["a"] = saveList(t, second, "a", newConvo("other", 9, 9).call(json.RawMessage(`"system"`), nil)[1:])
		k.order = append(k.order, "a")
		k.save("s", pruneNow.Add(time.Second), evs)
		k.check(dir)
	}
}

// AC4: a call with no row after the ones it shares counts for its request, not for less than none.
func TestLists_CallsWithNoAnswerWearAList(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	k := newTalker(t, s)
	db := rawDB(t, dir)
	c := newConvo("c", 6, 16)
	at := pruneNow
	tick := func() time.Time { at = at.Add(time.Second); return at }
	full := k.save("s", tick(), c.call(json.RawMessage(`"system"`), nil))
	for range 4 { // the network is down
		evs := c.call(json.RawMessage(`"system"`), nil)
		k.save("s", tick(), evs[:len(evs)-2])
	}
	for range 16 {
		k.say("s", tick(), c)
	}
	own := count(t, db, `SELECT COUNT(*) FROM events WHERE request_id IN (SELECT request_id FROM event_shares WHERE source = ?)`, full)
	if max := 2 * len(k.want[full]); own > max {
		t.Errorf("the calls on a list of %d rows have %d of their own", len(k.want[full]), own)
	}
	k.check(dir)
}

// Rule 1 (R1): a row that differs in any one column is not shared, nor is any row after it.
func TestListsRule1_EveryColumnCounts(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	h1, h2 := []byte(`"one"`), []byte(`"two"`)
	contents := []core.Content{{Hash: sum(h1), Bytes: h1}, {Hash: sum(h2), Bytes: h2}}
	list := func() []core.StoredEvent {
		out := []core.StoredEvent{{Kind: core.KindRequest, Payload: json.RawMessage(`{}`)}}
		for i := 1; i <= 20; i++ {
			out = append(out, core.StoredEvent{Seq: i, Kind: core.KindMessage, Source: core.SourceRequestHistory,
				ContentHash: sum(h1), ToolCallID: "t", Payload: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i))})
		}
		return out
	}
	n := 0
	save := func(key string, evs []core.StoredEvent) string {
		n++
		id := fmt.Sprintf("e%d", n)
		send(t, s, id, key, pruneNow.Add(time.Duration(n)*time.Second), []byte(id))
		if err := s.SaveParse(t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
			t.Fatal(err)
		}
		sameList(t, openReader(t, dir), id, wantList(id, evs))
		return id
	}
	for name, change := range map[string]func(*core.StoredEvent){
		"kind":         func(e *core.StoredEvent) { e.Kind = core.KindToolCall },
		"source":       func(e *core.StoredEvent) { e.Source = core.SourceResponse },
		"no source":    func(e *core.StoredEvent) { e.Source = "" },
		"partial":      func(e *core.StoredEvent) { e.Partial = true },
		"content_hash": func(e *core.StoredEvent) { e.ContentHash = sum(h2) },
		"no hash":      func(e *core.StoredEvent) { e.ContentHash = "" },
		"tool_call_id": func(e *core.StoredEvent) { e.ToolCallID = "u" },
		"payload":      func(e *core.StoredEvent) { e.Payload = json.RawMessage(`{"n": 15}`) },
	} {
		for _, first := range []bool{true, false} { // the changed list is stored first, or second
			a, b := list(), list()
			if change(&b[15]); first {
				a, b = b, a
			}
			key := fmt.Sprint(name, first)
			save(key, a)
			if _, up := sourceOf(t, db, save(key, b)); up != 14 {
				t.Errorf("%s: rows 1 to %d are shared, want 14", key, up)
			}
		}
	}
	// An answer is not shared, also when two calls have the same one.
	same := list()
	same[15].Source = core.SourceResponse
	save("answer", same)
	if _, up := sourceOf(t, db, save("answer", same)); up != 14 {
		t.Errorf("the same answer: rows 1 to %d are shared, want 14", up)
	}
	// A list that an older gateway stored with another schema version, read from the store.
	save("version", list())
	if _, err := db.Exec(`UPDATE events SET schema_version = schema_version + 1 WHERE request_id = ? AND seq = 15`, fmt.Sprintf("e%d", n)); err != nil {
		t.Fatal(err)
	}
	s.ForgetListsForTest()
	if _, up := sourceOf(t, db, save("version", list())); up != 14 {
		t.Errorf("another schema version: rows 1 to %d are shared, want 14", up)
	}
}

// AC2, AC6: each guard of the insert refuses on its own, whatever chose the source.
func TestLists_TheInsertRefuses(t *testing.T) {
	t.Parallel()
	fast(t)
	base := t.TempDir()
	s, _ := open(t, base)
	k := newTalker(t, s)
	full := k.say("s", pruneNow, newConvo("a", 5, 20))
	second := k.say("s", pruneNow.Add(time.Second), newConvo("b", 6, 20))
	send(t, s, "new", "s", pruneNow.Add(time.Minute), []byte("new"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	files := readTree(t, base)
	for name, c := range map[string]struct{ change, id, source string }{
		"nothing wrong":              {"", "new", full},
		"the source shares":          {`DELETE FROM events WHERE request_id = ?2 AND seq BETWEEN 30 AND 31; INSERT INTO event_shares VALUES (?1, ?2, 1)`, "new", full},
		"no row 1":                   {`DELETE FROM events WHERE request_id = ?1 AND seq = 1`, "new", full},
		"no last row":                {`DELETE FROM events WHERE request_id = ?1 AND seq = 10`, "new", full},
		"another session":            {`UPDATE exchanges SET session_key = 'other' WHERE request_id = ?1`, "new", full},
		"no session":                 {`UPDATE exchanges SET session_key = NULL WHERE request_id = ?1`, "new", full},
		"another client":             {`UPDATE exchanges SET client = 'other' WHERE request_id = ?1`, "new", full},
		"the source is going":        {`INSERT INTO prune_marks (principal_id, client, session_key, cutoff) SELECT principal_id, client, session_key, ended_at + 1 FROM exchanges WHERE request_id = ?1`, "new", full},
		"others share from the call": {`INSERT INTO event_shares VALUES ('new', ?1, 1)`, full, second},
	} {
		dir := t.TempDir()
		writeTree(t, dir, files)
		db := rawDB(t, dir)
		if c.change != "" {
			args := []any{full, second}
			if !strings.Contains(c.change, "?2") {
				args = args[:1]
			}
			if _, err := db.Exec(c.change, args...); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		r, err := db.Exec(store.InsertShareSQLForTest, c.id, c.source, 10)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n, _ := r.RowsAffected(); (n == 1) != (name == "nothing wrong") {
			t.Errorf("%s: %d shares were stored", name, n)
		}
	}
}

// E1: a call stored late shares from no call that started after it.
func TestLists_NoShareFromALaterCall(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	k := newTalker(t, s)
	c := newConvo("c", 5, 20)
	k.say("s", pruneNow, c)
	if src, _ := sourceOf(t, rawDB(t, dir), k.say("s", pruneNow.Add(-time.Minute), c)); src != "" {
		t.Errorf("it shares from %s, which started later", src)
	}
	k.check(dir)
}

// Rule 2 (R2): the references of a call that are worked out again later are those of its whole
// list, also of the rows it shares.
func TestLists_ReferencesOfTheWholeList(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	b := []byte(`"only a payload names this"`)
	evs := []core.StoredEvent{{Kind: core.KindRequest, Payload: json.RawMessage(`{}`)}}
	for i := 1; i <= 10; i++ {
		evs = append(evs, core.StoredEvent{Seq: i, Kind: core.KindMessage, Source: core.SourceRequestHistory, Payload: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i))})
	}
	evs[5].Payload = json.RawMessage(`{"unknown":{"hash":"` + sum(b) + `"}}`)
	for i, id := range []string{"a", "b"} {
		send(t, s, id, "s", pruneNow.Add(time.Duration(i)*time.Second), []byte(id))
		if err := s.SaveParse(t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, []core.Content{{Hash: sum(b), Bytes: b}}); err != nil {
			t.Fatal(err)
		}
	}
	if src, _ := sourceOf(t, db, "b"); src != "a" {
		t.Fatalf("b shares from %q", src)
	}
	refs := func() int {
		return count(t, db, `SELECT COUNT(*) FROM event_content WHERE request_id = 'b' AND hash = ?`, sum(b))
	}
	if refs() != 1 {
		t.Fatal("recording did not list the hash")
	}
	if _, err := db.Exec(`DELETE FROM event_content WHERE request_id = 'b'; UPDATE prune_state SET legacy_below = 100`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.IndexLegacyForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	if refs() != 1 {
		t.Error("the hash that a shared row names is not listed for the call")
	}
}

// Rule 1 (R1): lists of any shape, from two programs, with tries that are rolled back and cleanups
// that are stopped; then the upgrade of all of them. LLMGW_RANDOM_STEPS gives the long run.
func TestLists_AnyShape(t *testing.T) {
	t.Parallel()
	fast(t)
	steps, seeds := 60, uint64(1)
	if v, err := strconv.Atoi(os.Getenv("LLMGW_RANDOM_STEPS")); err == nil {
		steps, seeds = v, 8
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			anyShape(t, seed, steps)
		})
	}
}

func anyShape(t *testing.T, seed uint64, steps int) {
	rng := rand.New(rand.NewPCG(seed, 4242))
	dir := t.TempDir()
	a, _ := open(t, dir)
	b, _ := open(t, dir)
	st := []*store.Store{a, b}
	db := rawDB(t, dir)
	hash := func(i int) core.Content {
		b := []byte(fmt.Sprintf(`"content %d"`, i))
		return core.Content{Hash: sum(b), Bytes: b}
	}
	type call struct {
		id, key string
		at      time.Time
		want    []store.EventRow
	}
	var calls []*call
	talks := make([][]core.StoredEvent, 4)
	nh := 0
	add := func(k int) {
		nh++
		e := core.StoredEvent{Kind: core.KindMessage, Source: core.SourceRequestHistory, Payload: json.RawMessage(fmt.Sprintf(`{"n":%d}`, nh))}
		if rng.IntN(2) == 0 {
			e.ContentHash = hash(rng.IntN(60)).Hash
		}
		if rng.IntN(5) == 0 {
			e.Kind, e.ToolCallID = core.KindToolCall, fmt.Sprintf("t%d", rng.IntN(30))
		}
		talks[k] = append(talks[k], e)
	}
	now := pruneNow.Add(-100 * 24 * time.Hour)
	shared := 0
	check := func(what string) {
		r := openReader(t, dir)
		live := calls[:0]
		for _, c := range calls {
			if _, err := r.Exchange(c.id); errors.Is(err, store.ErrNotFound) {
				if c.key != "" && count(t, db, `SELECT COUNT(*) FROM prune_marks WHERE session_key=?`, c.key) == 0 && count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id=?`, c.id) > 0 {
					t.Fatalf("%s: %s hidden", what, c.id)
				}
				continue
			}
			sameList(t, r, c.id, c.want)
			live = append(live, c)
		}
		calls = live
		assertConsistent(t, dir, db)
		_ = r.Close()
		if t.Failed() {
			t.Fatal(what)
		}
	}
	for step := range steps {
		now = now.Add(time.Duration(rng.IntN(400)) * time.Minute)
		switch op := rng.IntN(100); {
		case op < 90:
			k := rng.IntN(4)
			for range rng.IntN(4) {
				add(k)
			}
			if len(talks[k]) < 12 {
				for range 12 {
					add(k)
				}
			}
			list := append([]core.StoredEvent{{Kind: core.KindRequest, Payload: json.RawMessage(fmt.Sprintf(`{"r":%d}`, step))}}, talks[k]...)
			switch rng.IntN(14) {
			case 0: // an answer in the middle
				list[1+rng.IntN(len(list)-1)].Source = core.SourceResponse
			case 1:
				list[1+rng.IntN(len(list)-1)].Partial = true
			case 2:
				list = list[1:] // no request
			case 3:
				list = list[:1+rng.IntN(len(list))]
			case 4:
				i := 1 + rng.IntN(len(list)-1)
				list[i].Payload = json.RawMessage(`{"edited":` + fmt.Sprint(step) + `}`)
			case 5: // compacted
				talks[k] = append([]core.StoredEvent(nil), talks[k][len(talks[k])*2/3:]...)
			case 6:
				list[0].Source = core.SourceRequestHistory
			case 7:
				list[1+rng.IntN(len(list)-1)].ToolCallID = "other"
			}
			for range rng.IntN(3) {
				list = append(list, core.StoredEvent{Kind: core.KindUsage, Source: core.SourceResponse, Payload: json.RawMessage(`{"u":1}`)})
			}
			for i := range list {
				list[i].Seq = i
			}
			switch rng.IntN(20) {
			case 0: // a gap
				g := rng.IntN(len(list))
				for i := g; i < len(list); i++ {
					list[i].Seq++
				}
			case 1: // out of order
				rng.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
			}
			c := &call{id: fmt.Sprintf("c%04d", step), key: fmt.Sprintf("s%d", rng.IntN(2))}
			if rng.IntN(12) == 0 {
				c.key = ""
			}
			c.at = now
			switch rng.IntN(5) {
			case 0:
				c.at = now.Add(-time.Duration(rng.IntN(3000)) * time.Minute)
			case 1:
				if len(calls) > 0 {
					c.at = calls[len(calls)-1].at
				}
			}
			s := st[rng.IntN(2)]
			if rng.IntN(20) == 0 {
				s.ForgetListsForTest()
			}
			send(t, s, c.id, c.key, c.at, []byte("body "+c.id))
			var cs []core.Content
			for i := range 60 {
				h := hash(i)
				for _, e := range list {
					if e.ContentHash == h.Hash {
						cs = append(cs, h)
						break
					}
				}
			}
			save := func() error {
				return s.SaveParse(context.Background(), c.id, core.PrincipalLocal, core.ParseOK, list, cs)
			}
			if rng.IntN(15) == 0 { // the first try is rolled back
				if _, err := db.Exec(`CREATE TRIGGER boom BEFORE INSERT ON event_content WHEN NEW.hash='' BEGIN SELECT RAISE(ABORT,'boom'); END`); err != nil {
					t.Fatal(err)
				}
				if save() == nil {
					t.Fatal("no failure")
				}
				if _, err := db.Exec(`DROP TRIGGER boom`); err != nil {
					t.Fatal(err)
				}
			}
			if err := save(); err != nil {
				t.Fatal(err)
			}
			if err := save(); err == nil {
				t.Fatal("a second parse went through")
			}
			if src, _ := sourceOf(t, db, c.id); src != "" {
				shared++
			}
			seqs := map[int]core.StoredEvent{}
			max := 0
			for _, e := range list {
				seqs[e.Seq] = e
				if e.Seq > max {
					max = e.Seq
				}
			}
			var in []core.StoredEvent
			for i := 0; i <= max; i++ {
				if e, ok := seqs[i]; ok {
					in = append(in, e)
				}
			}
			c.want = wantList(c.id, in)
			calls = append(calls, c)
		default:
			cut := now.Add(-time.Duration(rng.IntN(10000)) * time.Minute)
			left := rng.IntN(25)
			s := st[rng.IntN(2)]
			s.SetPruneStepForTest(func(string) error {
				if left--; left < 0 {
					return errors.New("stop")
				}
				return nil
			})
			_, _ = s.Prune(context.Background(), cut, store.PruneOptions{})
			s.SetPruneStepForTest(nil)
			check(fmt.Sprintf("seed %d step %d after a stopped cleanup", seed, step))
		}
	}
	check("end")
	// down to 10 and up again
	_ = a.Close()
	_ = b.Close()
	n := len(calls)
	toSchema10(t, dir)
	_, _ = open(t, dir)
	check("upgraded")
	if len(calls) != n {
		t.Fatalf("%d calls, were %d", len(calls), n)
	}
	if shared < steps/4 {
		t.Errorf("seed %d: %d calls shared", seed, shared)
	}
}
