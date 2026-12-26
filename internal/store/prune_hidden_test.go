package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// twin writes the same made-up store twice: A with an old session, B without it. Rows
// that both hold are written in the same order, so their ids match.
type twin struct {
	t    *testing.T
	a, b *store.Store
	adir string
	bdir string
}

var (
	twinKeep = store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "keep"}
	twinOld  = store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "old"}
)

// session writes calls, hook events (with a work folder), a file effect pointing at a hook
// event and a snapshot row for id, at at, into each store given.
func (w *twin) session(id store.SessionIdent, tag string, at time.Time, stores ...*store.Store) {
	w.t.Helper()
	for _, s := range stores {
		f := newFx(w.t, s)
		for i := range 3 {
			rid := fmt.Sprintf("%s-%d", tag, i)
			if err := f.save(rid, id.Key, at.Add(time.Duration(i)*time.Minute), []byte("req "+rid), []byte(`{"m":"`+rid+`"}`)); err != nil {
				w.t.Fatal(err)
			}
		}
		rec := hookRec(`{"hook":"`+tag+`"}`, core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: id.Key, WorkDir: "/w/" + tag,
			ToolName: "Bash", ToolInput: []byte(`{"in":"` + tag + `"}`)}, at)
		if err := s.SaveHook(w.t.Context(), rec); err != nil {
			w.t.Fatal(err)
		}
		copyOf := []byte("copy of " + tag)
		e := core.Effect{Kind: core.EffectFileChange, At: at, Principal: id.Principal, Client: id.Client, SessionKey: id.Key,
			Root: "/w", Path: "/w/" + tag, Change: core.FileModified, Mode: "git", HookID: rec.ID, AfterHash: store.ContentHash(copyOf)}
		cp := store.Checkpoint{Effects: []core.Effect{e}, Copies: [][]byte{copyOf},
			Upserts: []store.SnapshotRow{{Root: "/w", Path: tag, Hash: "h", CopyHash: store.ContentHash(copyOf)}}}
		if err := s.SaveCheckpoint(w.t.Context(), id, cp); err != nil {
			w.t.Fatal(err)
		}
		net := core.Effect{Kind: core.EffectNetConn, At: at, EndedAt: at.Add(time.Second), Principal: id.Principal,
			Client: id.Client, SessionKey: id.Key, Host: tag + ".example", Port: 443, Via: "connect", Outcome: core.NetOK}
		if err := s.SaveEffects(w.t.Context(), []core.Effect{net}, nil); err != nil {
			w.t.Fatal(err)
		}
	}
}

// loose writes a call, a hook event and a connection with no session, today.
func (w *twin) loose(stores ...*store.Store) {
	w.t.Helper()
	for _, s := range stores {
		f := newFx(w.t, s)
		if err := f.save("loose-0", "", pruneNow.Add(-time.Hour), []byte("loose req"), []byte(`{"m":"loose"}`)); err != nil {
			w.t.Fatal(err)
		}
		f.hook("", pruneNow.Add(-time.Hour), "loose hook")
		f.conn(pruneNow.Add(-time.Hour), pruneNow.Add(-time.Hour+time.Second))
	}
}

// norm is v as JSON values with every row id, rowid and generation dropped: they depend on
// what else the store held, not on what a reader shows.
func norm(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	var out any
	_ = json.Unmarshal(b, &out)
	var drop func(any) any
	drop = func(x any) any {
		switch y := x.(type) {
		case map[string]any:
			for _, k := range []string{"ID", "id", "RowID", "HookID", "MaxID", "ExMaxRow", "HookMaxID", "Gen", "max"} {
				delete(y, k)
			}
			for k, e := range y {
				y[k] = drop(e)
			}
		case []any:
			for i, e := range y {
				y[i] = drop(e)
			}
		}
		return x
	}
	return drop(out)
}

// reads runs every reader the store has over the session tables and returns each result
// by name. An error counts by whether it is ErrNotFound.
func reads(t *testing.T, s *store.Store, dir string) map[string]any {
	t.Helper()
	r := openReader(t, dir)
	c := r.WithContext(t.Context())
	out := map[string]any{}
	put := func(name string, v any, err error) {
		switch {
		case errors.Is(err, store.ErrNotFound):
			out[name] = "not found"
		case err != nil:
			t.Fatalf("%s: %v", name, err)
		default:
			out[name] = norm(v)
		}
	}
	both := []store.SessionIdent{twinKeep, twinOld}
	for _, id := range both {
		k := id.Key
		v1, err := r.SessionsByKey(k)
		put("SessionsByKey "+k, v1, err)
		v2, err := r.SessionExchanges(id.Principal, id.Client, k)
		put("Reader.SessionExchanges "+k, v2, err)
		v3, err := c.SessionExchanges(id.Principal, id.Client, k)
		put("SessionExchanges "+k, v3, err)
		v4, err := r.HookEvents(id.Principal, id.Client, k)
		put("Reader.HookEvents "+k, v4, err)
		v5, err := c.HookEvents(id.Principal, id.Client, k)
		put("HookEvents "+k, v5, err)
		v6, err := c.SessionByKey(id.Principal, id.Client, k)
		put("SessionByKey "+k, v6, err)
		rows, max, err := c.SessionSnapshot(id.Principal, id.Client, k)
		put("SessionSnapshot "+k, []any{rows, max > 0}, err)
		v7, err := c.ListEffects(id, 0, 100)
		put("ListEffects "+k, v7, err)
		v8, err := c.SessionEffects(id)
		put("SessionEffects "+k, v8, err)
		last, err := s.LastHookBefore(t.Context(), id, 1<<40)
		put("LastHookBefore "+k, last.UnixNano(), err)
	}
	for _, tag := range []string{"old-0", "old-1", "new-0", "keep-0", "loose-0"} {
		v1, err := r.Exchange(tag)
		put("Reader.Exchange "+tag, v1, err)
		v2, err := c.Exchange(tag)
		put("Exchange "+tag, v2, err)
		v3, err := r.Events(tag)
		put("Reader.Events "+tag, v3, err)
		v4, err := c.Events(tag)
		put("Events "+tag, v4, err)
		v5, err := c.CallEvents(tag)
		put("CallEvents "+tag, v5, err)
		_, err = c.RowID(tag)
		put("RowID "+tag, err == nil, err)
	}
	v, err := r.SessionRows(0)
	put("SessionRows", v, err)
	l, err := r.Last()
	put("Last", l, err)
	u, err := r.UngroupedSummary()
	put("Reader.UngroupedSummary", u, err)
	u2, err := c.UngroupedSummary()
	put("UngroupedSummary", u2, err)
	ue, err := r.UngroupedExchanges(0)
	put("UngroupedExchanges", ue, err)
	up, err := c.UngroupedPage(nil, 50)
	put("UngroupedPage", up, err)
	hc, err := r.UngroupedHookCount()
	put("Reader.UngroupedHookCount", hc, err)
	hc2, err := c.UngroupedHookCount()
	put("UngroupedHookCount", hc2, err)
	sp, err := c.SessionPage(nil, 50)
	put("SessionPage", sp, err)
	spa, err := c.SessionPageAt(0, 50)
	put("SessionPageAt", spa, err)
	spt, n, err := c.SessionPageTotal(nil, 50)
	put("SessionPageTotal", []any{spt, n}, err)
	spat, n2, err := c.SessionPageAtTotal(0, 50)
	put("SessionPageAtTotal", []any{spat, n2}, err)
	sc, err := c.SessionCount()
	put("SessionCount", sc, err)
	es, err := c.ExchangesSince(0)
	put("ExchangesSince", es, err)
	st, err := c.ExchangeStubsSince(0)
	put("ExchangeStubsSince", st, err)
	sv, err := c.SessionVersions(both)
	put("SessionVersions", byKey(sv), err)
	sf, err := c.SessionFolders(both)
	put("SessionFolders", byKey(sf), err)
	ids, err := c.SessionIdents()
	slices.SortFunc(ids, func(x, y store.SessionIdent) int { return cmpStr(x.Key, y.Key) })
	put("SessionIdents", ids, err)
	ch, sites, err := c.EffectTotalsSince(0)
	put("EffectTotalsSince", []int{ch, sites}, err)
	hs, err := c.HookSessionsSince(0)
	put("HookSessionsSince", hs, err)
	th, err := c.ToolHooksSince(0)
	put("ToolHooksSince", sortedByJSON(th), err)
	cs, err := c.CallSessionsSince(0)
	put("CallSessionsSince", sortedByJSON(cs), err)
	hooked, err := c.HookedSessions(both)
	put("HookedSessions", byKey(hooked), err)
	for _, id := range both {
		ct, err := c.CapturedTools(id)
		put("CapturedTools "+id.Key, ct, err)
	}
	all := func([]byte) bool { return true }
	ce, err := c.CallEventsBetween(0, math.MaxInt64, all)
	put("CallEventsBetween", ce, err)
	each := map[string]http.Header{}
	err = c.EachRequestHeader(0, math.MaxInt64, all, func(id string, h http.Header) { each[id] = h })
	put("EachRequestHeader", each, err)
	hb, err := c.HookSessionsByHour(daysAgo(50).UnixNano(), 24*60)
	put("HookSessionsByHour", hb, err)
	ev, err := c.EffectVersions(both)
	put("EffectVersions", byKey(ev), err)
	ec, err := c.EffectCounts(both)
	put("EffectCounts", byKey(ec), err)
	un, err := c.ListUnassigned(0, 100)
	put("ListUnassigned", un, err)
	uc, err := c.UnassignedConnections()
	put("UnassignedConnections", uc, err)
	ug, err := c.UnassignedGroups()
	put("UnassignedGroups", ug, err)
	ub, err := c.UnassignedConnsBetween(0, 1<<62, 100)
	put("UnassignedConnsBetween", ub, err)
	uf, err := c.UnassignedFiles()
	put("UnassignedFiles", uf, err)
	luc, err := c.ListUnassignedConns("loose.example", 443, 0, 100)
	put("ListUnassignedConns", luc, err)
	luf, err := c.ListUnassignedFiles(0, 100)
	put("ListUnassignedFiles", luf, err)
	act, err := s.ActiveSessions(t.Context(), daysAgo(60))
	slices.SortFunc(act, func(x, y store.ActiveSession) int { return cmpStr(x.Key, y.Key) })
	put("ActiveSessions", act, err)
	return out
}

// sortedByJSON is list in the order of its JSON values without row ids, for a read that
// promises none.
func sortedByJSON[T any](list []T) []T {
	key := func(v T) string {
		b, _ := json.Marshal(norm(v))
		return string(b)
	}
	slices.SortFunc(list, func(x, y T) int { return cmpStr(key(x), key(y)) })
	return list
}

// byKey is m keyed by session key, so it encodes as JSON.
func byKey[T any](m map[store.SessionIdent]T) map[string]T {
	out := make(map[string]T, len(m))
	for id, v := range m {
		out[id.Key] = v
	}
	return out
}

func cmpStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// sameReads fails for every reader whose result differs between a and b.
func sameReads(t *testing.T, when string, a, b map[string]any) {
	t.Helper()
	for name, va := range a {
		if vb := b[name]; !reflect.DeepEqual(va, vb) {
			t.Errorf("%s: %s differs:\n with the marked session: %v\n without it:             %v", when, name, va, vb)
		}
	}
}

// D24: every reader of the session tables hides a marked session from the moment the mark
// commits: with the run stopped right after the mark, each one reads exactly as on a store
// that never held the session. A session used again after its mark shows its new rows only,
// as on a store that holds just those. After the run finishes, the same holds.
func TestPrune_EveryReaderHidesMarkedSessions(t *testing.T) {
	for _, usedAgain := range []bool{false, true} {
		t.Run(fmt.Sprintf("used_again=%v", usedAgain), func(t *testing.T) {
			w := &twin{t: t, adir: t.TempDir(), bdir: t.TempDir()}
			w.a, _ = open(t, w.adir)
			w.b, _ = open(t, w.bdir)
			w.session(twinKeep, "keep", daysAgo(1), w.a, w.b)
			w.loose(w.a, w.b)
			w.session(twinOld, "old", daysAgo(40), w.a)
			w.a.SetPruneStepForTest(func(step string) error {
				if step == "mark-commit" {
					return errors.New("stop after the mark")
				}
				return nil
			})
			if _, err := w.a.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err == nil {
				t.Fatal("the run did not stop")
			}
			w.a.SetPruneStepForTest(nil)
			if usedAgain {
				w.session(twinOld, "new", pruneNow.Add(-time.Minute), w.a, w.b)
			}
			sameReads(t, "after the mark", reads(t, w.a, w.adir), reads(t, w.b, w.bdir))
			if _, err := w.a.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err != nil {
				t.Fatal(err)
			}
			sameReads(t, "after the run", reads(t, w.a, w.adir), reads(t, w.b, w.bdir))
			assertConsistent(t, w.adir, rawDB(t, w.adir))
		})
	}
}
