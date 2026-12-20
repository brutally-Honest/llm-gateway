package ui

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

func unassignedConn(client, host string, port, at int, up, down int64) core.Effect {
	t := baseTime.Add(time.Duration(at) * time.Second)
	return core.Effect{Kind: core.EffectNetConn, At: t, EndedAt: t.Add(time.Second), Principal: core.PrincipalLocal,
		Client: client, Host: host, Port: port, Via: "connect", Outcome: core.NetOK, BytesUp: up, BytesDown: down}
}

// groupReaders keeps each groupsEnv reader for the test that reads the hub event.
var groupReaders = map[*apiEnv]*store.Reader{}

func groupsEnv(t *testing.T, rules map[string]ClientRules, effs []core.Effect) *apiEnv {
	t.Helper()
	e := newAPIEnv(t)
	r, err := store.OpenReader(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	groupReaders[e] = r
	e.h = testHandler(t, Deps{Addr: addr, Reader: r, Rules: rules, Now: func() time.Time { return baseTime.Add(100 * time.Second) }})
	if err := e.s.SaveEffects(t.Context(), effs, nil); err != nil {
		t.Fatal(err)
	}
	return e
}

func getGroups(t *testing.T, e *apiEnv) unassignedGroupsJSON {
	t.Helper()
	rec := e.get("/api/effects/unassigned/groups")
	if rec.Code != http.StatusOK {
		t.Fatalf("groups = %d %s", rec.Code, rec.Body)
	}
	var g unassignedGroupsJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	return g
}

var attrRules = map[string]ClientRules{"client-a": attrTestRules{}}

// spec 060: shape, totals, merge across clients, harness flag from the rules.
func TestUnassignedGroups_ShapeTotalsAndHarness(t *testing.T) {
	e := groupsEnv(t, attrRules, []core.Effect{
		unassignedConn("unknown", "harness.example", 443, 5, 10, 20),
		unassignedConn("client-a", "harness.example", 443, 6, 1, 2),
		unassignedConn("unknown", "example.com", 443, 7, 100, 200),
		unassignedConn("unknown", "example.com", 443, 8, 1, 1),
		unassignedConn("unknown", "example.com", 8080, 3, 0, 0),
		{Kind: core.EffectFileChange, At: baseTime, Principal: core.PrincipalLocal, Client: "unknown", Path: "/w/f", Change: core.FileCreated, Size: 3},
	})
	g := getGroups(t, e)
	if g.Connections != 5 || g.Harness != 2 || g.Files != 1 || len(g.Groups) != 3 {
		t.Fatalf("groups = %+v", g)
	}
	first := g.Groups[0]
	if first.Host != "example.com" || first.Port != 443 || first.Count != 2 || first.Up != 101 || first.Down != 201 ||
		first.Harness || first.Client != "" || first.Last != nsTime(baseTime.Add(8*time.Second).UnixNano()) {
		t.Errorf("first = %+v", first)
	}
	last := g.Groups[2]
	if last.Host != "harness.example" || !last.Harness || last.Client != "client-a" || last.Count != 2 || last.Up != 11 {
		t.Errorf("harness group = %+v (one group across clients)", last)
	}
}

// spec 060 D10: not harness first, newest last seen, most connections, host, port.
func TestUnassignedGroups_SortOrder(t *testing.T) {
	e := groupsEnv(t, attrRules, []core.Effect{
		unassignedConn("unknown", "harness.example", 443, 90, 0, 0), // harness: last despite newest
		unassignedConn("unknown", "old.example", 443, 1, 0, 0),
		unassignedConn("unknown", "old.example", 443, 2, 0, 0),
		unassignedConn("unknown", "new.example", 443, 50, 0, 0),
		unassignedConn("unknown", "tie-b.example", 443, 20, 0, 0), // same last: more connections first
		unassignedConn("unknown", "tie-b.example", 443, 20, 0, 0),
		unassignedConn("unknown", "tie-a.example", 443, 20, 0, 0),
		unassignedConn("unknown", "tie-c.example", 443, 20, 0, 0),
		unassignedConn("unknown", "tie-c.example", 80, 20, 0, 0),
	})
	var got []string
	for _, g := range getGroups(t, e).Groups {
		got = append(got, g.Host+":"+strconv.Itoa(g.Port))
	}
	want := []string{"new.example:443", "tie-b.example:443", "tie-a.example:443", "tie-c.example:80", "tie-c.example:443", "old.example:443", "harness.example:443"}
	if len(got) != len(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// spec 060: no client has attribution rules → nothing is harness; empty store → empty list.
func TestUnassignedGroups_NoRulesAndEmpty(t *testing.T) {
	e := groupsEnv(t, nil, []core.Effect{unassignedConn("unknown", "harness.example", 443, 1, 0, 0)})
	g := getGroups(t, e)
	if g.Connections != 1 || g.Harness != 0 || g.Groups[0].Harness {
		t.Errorf("groups without rules = %+v", g)
	}
	rec := groupsEnv(t, attrRules, nil).get("/api/effects/unassigned/groups")
	if !strings.Contains(rec.Body.String(), `"groups":[]`) {
		t.Errorf("empty groups = %s, want an empty array", rec.Body)
	}
}

// spec 060 AC: every place that shows the unassigned count agrees: the sessions list, the
// live hub event and the groups total count connections, harness included, and none of them
// counts unassigned file effects.
func TestUnassignedCount_ListHubAndGroupsAgree(t *testing.T) {
	e := groupsEnv(t, attrRules, []core.Effect{
		unassignedConn("unknown", "harness.example", 443, 1, 0, 0),
		unassignedConn("unknown", "harness.example", 443, 2, 0, 0),
		unassignedConn("unknown", "example.com", 443, 3, 0, 0),
		unassignedConn("unknown", "other.example", 80, 4, 0, 0),
		func() core.Effect {
			c := unassignedConn("client-a", "example.com", 443, 5, 0, 0)
			c.SessionKey = "s1"
			return c
		}(), // assigned
		{Kind: core.EffectFileChange, At: baseTime, Principal: core.PrincipalLocal, Client: "unknown", Path: "/w/a", Change: core.FileCreated},
		{Kind: core.EffectFileRead, At: baseTime, Principal: core.PrincipalLocal, Client: "unknown", Path: "/w/b"},
	})
	var list struct {
		Unassigned int `json:"unassigned_connections"`
	}
	if err := json.Unmarshal(e.get("/api/sessions").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	d := Deps{Reader: groupReaders[e]}
	ev, err := readEffectsEvent(t.Context(), d, sessIdent{})
	if err != nil || ev.Unassigned == nil {
		t.Fatalf("hub event = %+v, %v", ev, err)
	}
	g := getGroups(t, e)
	if list.Unassigned != 4 || *ev.Unassigned != 4 || g.Connections != 4 || g.Files != 2 {
		t.Errorf("list %d, hub %d, groups %d (files %d), want 4 4 4 and 2 files", list.Unassigned, *ev.Unassigned, g.Connections, g.Files)
	}
}

// spec 060: the per-group and file filters, their 400s and the unchanged default.
func TestUnassignedList_Filters(t *testing.T) {
	e := groupsEnv(t, attrRules, []core.Effect{
		unassignedConn("unknown", "harness.example", 443, 1, 0, 0),
		unassignedConn("unknown", "example.com", 443, 2, 0, 0),
		unassignedConn("unknown", "example.com", 8080, 3, 0, 0),
		unassignedConn("unknown", "example.com", 443, 4, 0, 0),
		{Kind: core.EffectFileChange, At: baseTime, Principal: core.PrincipalLocal, Client: "unknown", Path: "/w/a", Change: core.FileCreated},
	})
	list := func(path string) []effectJSON {
		t.Helper()
		rec := e.get(path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
		var p struct {
			Effects []effectJSON `json:"effects"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p.Effects
	}
	if n := len(list("/api/effects/unassigned")); n != 5 {
		t.Errorf("no params = %d rows, want all 5 as before", n)
	}
	rows := list("/api/effects/unassigned?host=example.com&port=443")
	if len(rows) != 2 || rows[0].Host != "example.com" || rows[1].Port != 443 {
		t.Errorf("group rows = %+v", rows)
	}
	if more := list("/api/effects/unassigned?host=example.com&port=443&after=" + strconv.Itoa(int(rows[0].ID)) + "&limit=1"); len(more) != 1 || more[0].ID != rows[1].ID {
		t.Errorf("paged = %+v", more)
	}
	if h := list("/api/effects/unassigned?host=harness.example&port=443"); len(h) != 1 || h[0].Attribution == nil || h[0].Attribution.Client != "client-a" {
		t.Errorf("harness group rows = %+v", h)
	}
	if f := list("/api/effects/unassigned?kind=file"); len(f) != 1 || f[0].Kind != "file_change" {
		t.Errorf("files = %+v", f)
	}
	for _, bad := range []string{
		"?host=example.com", "?port=443", "?host=example.com&port=65536",
		"?host=example.com&port=x", "?kind=net_conn", "?kind=", "?kind=file&host=example.com&port=443",
	} {
		if rec := e.get("/api/effects/unassigned" + bad); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", bad, rec.Code)
		}
	}
}

// spec 060: hostile text in a host comes back as data and groups by its exact bytes.
func TestUnassignedGroups_HostileHosts(t *testing.T) {
	hosts := []string{`<img src=x onerror=alert(1)>`, "</td><td>", "a\u202eb\u200bc", "x'; DROP TABLE effects;--", longHost()}
	var effs []core.Effect
	for i, h := range hosts {
		effs = append(effs, unassignedConn("unknown", h, 443, i+1, 1, 1))
	}
	e := groupsEnv(t, attrRules, effs)
	g := getGroups(t, e)
	seen := map[string]bool{}
	for _, x := range g.Groups {
		seen[x.Host] = true
	}
	for _, h := range hosts {
		if !seen[h] {
			t.Errorf("host %q missing from %+v", h, g.Groups)
		}
		rows := e.get("/api/effects/unassigned?port=443&host=" + url.QueryEscape(h))
		var p struct {
			Effects []effectJSON `json:"effects"`
		}
		if err := json.Unmarshal(rows.Body.Bytes(), &p); err != nil || len(p.Effects) != 1 || p.Effects[0].Host != h {
			t.Errorf("rows for %q = %s (%v)", h, rows.Body, err)
		}
	}
}

func longHost() string {
	b := make([]byte, 600)
	for i := range b {
		b[i] = 'h'
	}
	return string(b) + ".example"
}

// spec 060: the groups answer is memoised on the largest effect id, so a repeat read is
// served from memory and any newly stored effect, of a session or not, reads again.
func TestUnassignedGroups_MemoMovesWithNewEffects(t *testing.T) {
	e := groupsEnv(t, attrRules, []core.Effect{unassignedConn("unknown", "example.com", 443, 1, 0, 0)})
	if g := getGroups(t, e); g.Connections != 1 {
		t.Fatalf("first read = %+v, want 1 connection", g)
	}
	if g := getGroups(t, e); g.Connections != 1 {
		t.Fatalf("memoised read = %+v, want 1 connection", g)
	}
	assigned := unassignedConn("client-a", "example.com", 443, 2, 0, 0)
	assigned.SessionKey = "s1"
	if err := e.s.SaveEffects(t.Context(), []core.Effect{assigned}, nil); err != nil {
		t.Fatal(err)
	}
	if g := getGroups(t, e); g.Connections != 1 {
		t.Errorf("after an assigned effect = %+v, want still 1", g)
	}
	if err := e.s.SaveEffects(t.Context(), []core.Effect{unassignedConn("unknown", "new.example", 80, 3, 0, 0)}, nil); err != nil {
		t.Fatal(err)
	}
	if g := getGroups(t, e); g.Connections != 2 || len(g.Groups) != 2 || g.Groups[0].Host != "new.example" {
		t.Errorf("after a new unassigned connection = %+v, want 2 with new.example first", g)
	}
}
