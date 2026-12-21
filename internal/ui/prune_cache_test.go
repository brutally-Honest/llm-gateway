package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// pruneAt runs a cleanup of e's store at cutoff through a Pruner, as the server does.
func pruneAt(t *testing.T, e *apiEnv, cutoff time.Time) store.PruneResult {
	t.Helper()
	res, err := (&Pruner{Store: e.s, Dir: e.dir}).Run(t.Context(), cutoff, SourceCLI)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

// Trap 4: the unassigned-groups memo is keyed on the largest effect id, which a cleanup of
// old connections leaves as it was. The counts after a cleanup must be the new ones.
func TestPrune_UnassignedGroupsMemoMoves(t *testing.T) {
	e := groupsEnv(t, nil, []core.Effect{
		unassignedConn("unknown", "old.example", 443, 5, 1, 1), // ends at base+6s
		unassignedConn("unknown", "old.example", 443, 6, 1, 1), // ends at base+7s
		unassignedConn("unknown", "new.example", 443, 50, 1, 1),
	})
	if g := getGroups(t, e); g.Connections != 3 || len(g.Groups) != 2 {
		t.Fatalf("before: %+v", g)
	}
	if res := pruneAt(t, e, baseTime.Add(20*time.Second)); res.Effects != 2 {
		t.Fatalf("cleanup deleted %d effects, want 2", res.Effects)
	}
	g := getGroups(t, e)
	if g.Connections != 1 || len(g.Groups) != 1 || g.Groups[0].Host != "new.example" {
		t.Errorf("after the cleanup: %+v, want only new.example", g)
	}
}

// Trap 4, E7: a session deleted by a cleanup and then stored again under the same key, with
// the same counts and (exchanges has no AUTOINCREMENT) the same rowid, must not be served
// from the caches that hold the deleted one.
func TestPrune_RecreatedSessionNotServedFromCache(t *testing.T) {
	e := withRules(t)
	h := testHandler(t, Deps{Addr: addr, Reader: e.d.Reader, Rules: e.d.Rules, Now: func() time.Time { return baseTime.Add(time.Hour) }})
	e.call("a", 10, 0, 100, "user:the deleted prompt")
	id := encodeID(t, core.PrincipalLocal, "cc", "k")
	view := func() string {
		rec := do(t, h, "GET", "/api/sessions/"+id+"/view", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("view = %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if v := view(); !strings.Contains(v, "the deleted prompt") {
		t.Fatalf("fixture: view lacks the prompt: %s", v)
	}
	r := e.d.Reader.WithContext(t.Context())
	ident := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "k"}
	before, _ := r.SessionVersions([]store.SessionIdent{ident})

	pruneAt(t, e.apiEnv, baseTime.Add(time.Minute))
	if rec := do(t, h, "GET", "/api/sessions/"+id+"/view", nil); rec.Code != http.StatusNotFound {
		t.Errorf("view of the deleted session = %d, want 404", rec.Code)
	}
	e.call("a", 10, 0, 100, "user:a new prompt")
	after, _ := r.SessionVersions([]store.SessionIdent{ident})
	if before[ident].ExMaxRow != after[ident].ExMaxRow || before[ident].ExCount != after[ident].ExCount {
		t.Logf("versions %+v / %+v differ beyond the generation; the test still holds", before[ident], after[ident])
	}
	v := view()
	if strings.Contains(v, "the deleted prompt") || !strings.Contains(v, "a new prompt") {
		t.Errorf("view after the session came back shows the deleted one: %s", v)
	}
}

// AC18: when the generation moves (a cleanup here or in another process), every open stream
// gets a "pruned" event and ends, and the hub's in-memory caches are emptied.
func TestPrune_StreamsGetPrunedEvent(t *testing.T) {
	old := pruneWatchEvery
	pruneWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { pruneWatchEvery = old })
	e := newStreamEnv(t, nil)
	e.save("a", "old", "cc", 10)
	s := e.open("/api/stream")
	s.next()
	// Another process's cleanup: through the store directly, no hub involved.
	if _, err := e.s.Prune(t.Context(), baseTime.Add(time.Minute), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	var got sseEvent
	for got.event != "pruned" {
		got = s.next()
	}
	var body struct{ Generation int64 }
	if err := json.Unmarshal([]byte(got.data), &body); err != nil || body.Generation < 1 {
		t.Errorf("pruned event data = %q (%v)", got.data, err)
	}
	for s.sc.Scan() {
	}
	if e.hub.Timelines().ll.Len() != 0 || e.hub.Digests().ll.Len() != 0 {
		t.Error("in-memory caches still hold entries after the cleanup")
	}
}

// AC6: a cleanup removes the view-cache entries of the sessions it deleted, in every build
// folder, and any entry whose session the store no longer holds; it keeps the others and
// temp files.
func TestPrune_ViewCacheEntriesRemoved(t *testing.T) {
	e := newAPIEnv(t)
	e.save("a", "old", "cc", 10)
	e.save("b", "kept", "cc", 500)
	gone := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "old"}
	kept := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "kept"}
	orphan := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "never-stored"}
	var files []string
	for _, build := range []string{"aaaa", "bbbb"} {
		for _, kind := range []string{diskMemoDir, diskViewDir} {
			dir := filepath.Join(e.dir, diskDirName, build, kind)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{fileName(gone), fileName(kept), fileName(orphan), diskTmp + "123"} {
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte("{}\nsession text"), 0o600); err != nil {
					t.Fatal(err)
				}
				files = append(files, p)
			}
		}
	}
	pruneAt(t, e, baseTime.Add(time.Minute))
	for _, p := range files {
		_, err := os.Stat(p)
		name := filepath.Base(p)
		keep := name == fileName(kept) || strings.HasPrefix(name, diskTmp)
		if keep && err != nil {
			t.Errorf("%s removed, want kept", p)
		}
		if !keep && err == nil {
			t.Errorf("%s kept, want removed", p)
		}
	}
}

// Trap 4: an entry the cache writer puts on disk while a cleanup deletes its session (the
// cleanup committing between the writer's check and its rename) is removed by the writer's
// check after the write.
func TestPrune_DiskEntryWrittenDuringCleanupRemoved(t *testing.T) {
	e := newDiskEnv(t)
	e.call("a", 10, 0, 100, "user:hello")
	ident := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "k"}
	r := e.d.Reader.WithContext(t.Context())
	vers, _ := r.SessionVersions([]store.SessionIdent{ident})
	effs, _ := r.EffectVersions([]store.SessionIdent{ident})
	diskAfterCheck = func() {
		diskAfterCheck = nil
		if _, err := e.s.Prune(context.Background(), baseTime.Add(time.Minute), store.PruneOptions{}); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { diskAfterCheck = nil })
	e.disk.PutMemo(ident, vers[ident], effs[ident], digestMemo{})
	e.flush()
	if got := e.files(diskMemoDir); len(got) != 0 {
		t.Errorf("memo files left after the session was deleted: %v", got)
	}
}

// Trap 4: a cleanup that deletes the row the high-water mark rests on must not stop the
// cache from writing entries afterwards.
func TestPrune_HighWaterRebasedAfterCleanup(t *testing.T) {
	e := newDiskEnv(t)
	e.call("a", 10, 0, 100, "user:old")
	hook := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", ReceivedAt: baseTime.Add(11 * time.Second),
		Payload: []byte(`{}`), Event: core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: "k"}}
	if err := e.s.SaveHook(t.Context(), hook); err != nil {
		t.Fatal(err)
	}
	put := func(key string) {
		ident := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: key}
		r := e.d.Reader.WithContext(t.Context())
		vers, _ := r.SessionVersions([]store.SessionIdent{ident})
		effs, _ := r.EffectVersions([]store.SessionIdent{ident})
		e.disk.PutMemo(ident, vers[ident], effs[ident], digestMemo{})
		e.flush()
	}
	put("k") // the mark now rests on k's hook event
	e.save("b", "kept", "cc", 7200)
	pruneAt(t, e.apiEnv, baseTime.Add(time.Hour))
	put("kept") // no hook event: its own mark has hook id 0
	ident := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "kept"}
	if _, err := os.Stat(e.disk.path(diskMemoDir, ident)); err != nil {
		t.Errorf("entry not written after the cleanup deleted the mark's row: %v", err)
	}
}
