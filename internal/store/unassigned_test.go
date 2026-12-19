package store_test

import (
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

func conn(session, client, host string, port int, at int64, up, down int64) core.Effect {
	return core.Effect{Kind: core.EffectNetConn, At: time.Unix(at, 0), Principal: "local", Client: client,
		SessionKey: session, Host: host, Port: port, Via: "connect", BytesUp: up, BytesDown: down, Outcome: core.NetOK}
}

// spec 060: groups add up per client, host and port; assigned effects and files are left
// out; the counts equal UnassignedConnections.
func TestUnassignedGroups_SumsAndKinds(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	effs := []core.Effect{
		conn("", "unknown", "a.example", 443, 10, 1, 2),
		conn("", "unknown", "a.example", 443, 30, 10, 20),
		conn("", "unknown", "a.example", 8443, 20, 5, 5),
		conn("", "client-a", "a.example", 443, 40, 100, 200),
		conn("s1", "client-a", "a.example", 443, 50, 9, 9), // assigned: not counted
		{Kind: core.EffectFileChange, At: time.Unix(60, 0), Principal: "local", Client: "unknown", Path: "/w/x", Change: core.FileCreated, Size: 1},
	}
	if err := s.SaveEffects(t.Context(), effs, nil); err != nil {
		t.Fatal(err)
	}
	c := openReader(t, dir).WithContext(t.Context())
	got, err := c.UnassignedGroups()
	if err != nil {
		t.Fatal(err)
	}
	type k struct {
		client, host string
		port         int
	}
	by := map[k]store.UnassignedGroup{}
	total := 0
	for _, g := range got {
		by[k{g.Client, g.Host, g.Port}] = g
		total += g.Count
	}
	if len(got) != 3 {
		t.Fatalf("groups = %+v, want 3", got)
	}
	g := by[k{"unknown", "a.example", 443}]
	if g.Count != 2 || g.BytesUp != 11 || g.BytesDown != 22 || g.Last != time.Unix(30, 0).UnixNano() {
		t.Errorf("a.example:443 = %+v", g)
	}
	if n, _ := c.UnassignedConnections(); n != total || n != 4 {
		t.Errorf("UnassignedConnections = %d, groups sum %d, want 4", n, total)
	}
	if n, err := c.UnassignedFiles(); err != nil || n != 1 {
		t.Errorf("UnassignedFiles = %d, %v, want 1", n, err)
	}
}

// spec 060: one group's rows and the file rows page by id, and only their own kind.
func TestUnassignedLists_FilterAndPage(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	file := core.Effect{Kind: core.EffectFileChange, At: time.Unix(5, 0), Principal: "local", Client: "unknown", Path: "/w/x", Change: core.FileCreated, Size: 1}
	effs := []core.Effect{
		conn("", "unknown", "a.example", 443, 1, 0, 0), file,
		conn("", "unknown", "b.example", 443, 2, 0, 0),
		conn("", "unknown", "a.example", 443, 3, 0, 0),
		conn("", "unknown", "a.example", 80, 4, 0, 0),
		conn("", "unknown", "a.example", 443, 6, 0, 0),
		conn("s1", "unknown", "a.example", 443, 7, 0, 0),
	}
	if err := s.SaveEffects(t.Context(), effs, nil); err != nil {
		t.Fatal(err)
	}
	c := openReader(t, dir).WithContext(t.Context())
	first, err := c.ListUnassignedConns("a.example", 443, 0, 2)
	if err != nil || len(first) != 2 {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	rest, err := c.ListUnassignedConns("a.example", 443, first[1].ID, 2)
	if err != nil || len(rest) != 1 {
		t.Fatalf("rest = %+v, %v", rest, err)
	}
	for _, e := range append(first, rest...) {
		if e.Host != "a.example" || e.Port != 443 || e.SessionKey != "" || e.Kind != "net_conn" {
			t.Errorf("row %+v is not an unassigned a.example:443 connection", e)
		}
	}
	files, err := c.ListUnassignedFiles(0, 10)
	if err != nil || len(files) != 1 || files[0].Kind != "file_change" {
		t.Fatalf("files = %+v, %v", files, err)
	}
	if none, _ := c.ListUnassignedFiles(files[0].ID, 10); len(none) != 0 {
		t.Errorf("files after the last = %+v", none)
	}
	// a hostile host is a bound value, not SQL
	if rows, err := c.ListUnassignedConns("' OR 1=1 --", 443, 0, 10); err != nil || len(rows) != 0 {
		t.Errorf("hostile host rows = %+v, %v", rows, err)
	}
}
