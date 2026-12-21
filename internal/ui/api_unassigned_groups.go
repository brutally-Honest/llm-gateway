package ui

import (
	"net/http"
	"sort"
	"strconv"
	"sync"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/effects"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// unassignedGroupJSON is the unassigned connections to one host and port: how many, the
// bytes each way and when the newest started. Harness and Client say whether a registered
// client's attribution rules call the host that client's own traffic; they are computed on
// each request from the rules, never stored.
type unassignedGroupJSON struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Count   int    `json:"count"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
	Last    string `json:"last"`
	Harness bool   `json:"harness"`
	Client  string `json:"client,omitempty"`
}

// unassignedGroupsJSON is GET /api/effects/unassigned/groups. Connections is every
// unassigned connection, harness included: the number the sessions list and the live
// stream also call unassigned_connections. Harness is how many of them are in harness
// groups; Files counts the unassigned effects that are not connections.
type unassignedGroupsJSON struct {
	Connections int                   `json:"connections"`
	Harness     int                   `json:"harness"`
	Files       int                   `json:"files"`
	Groups      []unassignedGroupJSON `json:"groups"`
}

// buildUnassignedGroups merges the store's per-client groups by host and port, labels each
// from the clients' attribution rules and sorts them (research D10): groups that are not
// harness first, then newest last seen, then most connections, then host, then port.
func (d Deps) buildUnassignedGroups(rows []store.UnassignedGroup) ([]unassignedGroupJSON, int, int) {
	type key struct {
		host string
		port int
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Client < rows[j].Client })
	idx := map[key]int{}
	var groups []unassignedGroupJSON
	var lasts []int64
	total, harness := 0, 0
	for _, r := range rows {
		k := key{r.Host, r.Port}
		i, ok := idx[k]
		if !ok {
			g := unassignedGroupJSON{Host: r.Host, Port: r.Port}
			a := effects.Unassigned(store.EffectRow{Kind: string(core.EffectNetConn), Host: r.Host}, d.harnessLookup(r.Client))
			g.Harness, g.Client = a.Label == core.AttrHarness, a.Client
			i = len(groups)
			idx[k] = i
			groups = append(groups, g)
			lasts = append(lasts, 0)
		}
		g := &groups[i]
		g.Count += r.Count
		g.Up += r.BytesUp
		g.Down += r.BytesDown
		lasts[i] = max(lasts[i], r.Last)
		total += r.Count
		if g.Harness {
			harness += r.Count
		}
	}
	order := make([]int, len(groups))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := groups[order[a]], groups[order[b]]
		switch {
		case x.Harness != y.Harness:
			return !x.Harness
		case lasts[order[a]] != lasts[order[b]]:
			return lasts[order[a]] > lasts[order[b]]
		case x.Count != y.Count:
			return x.Count > y.Count
		case x.Host != y.Host:
			return x.Host < y.Host
		}
		return x.Port < y.Port
	})
	out := make([]unassignedGroupJSON, 0, len(groups))
	for _, i := range order {
		g := groups[i]
		g.Last = nsTime(lasts[i])
		out = append(out, g)
	}
	return out, total, harness
}

// unassignedMemo holds the last groups answer and the stamp it was read at: the largest
// effect id and the prune generation. Effects are never updated; an insert raises the id
// and a cleanup, the only delete, raises the generation (spec 061). So while the stamp is
// the same the answer is too; the stamp is two lookups, the groups a scan of every effect.
type unassignedMemo struct {
	mu    sync.Mutex
	stamp [2]int64
	ok    bool
	out   unassignedGroupsJSON
}

func (m *unassignedMemo) get(stamp [2]int64) (unassignedGroupsJSON, bool) {
	if m == nil {
		return unassignedGroupsJSON{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.out, m.ok && m.stamp == stamp
}

func (m *unassignedMemo) put(stamp [2]int64, out unassignedGroupsJSON) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stamp, m.ok, m.out = stamp, true, out
}

func (d Deps) listUnassignedGroups(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := storeCtx(r)
	defer cancel()
	c := d.Reader.WithContext(ctx)
	// The stamp is read before the groups, so a row stored or deleted in between only makes
	// the next request read again.
	maxID, gen, err := c.EffectStamp()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	stamp := [2]int64{maxID, gen}
	if out, ok := d.unassigned.get(stamp); ok {
		writeJSON(w, out)
		return
	}
	rows, err := c.UnassignedGroups()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	files, err := c.UnassignedFiles()
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	groups, total, harness := d.buildUnassignedGroups(rows)
	out := unassignedGroupsJSON{Connections: total, Harness: harness, Files: files, Groups: groups}
	d.unassigned.put(stamp, out)
	writeJSON(w, out)
}

// unassignedFilter is the optional narrowing of GET /api/effects/unassigned: one host and
// port, or the effects that are not connections.
type unassignedFilter struct {
	host  string
	port  int
	group bool
	files bool
}

// parseUnassignedFilter reads ?host=&port=&kind=; an invalid mix is a message for a 400.
func parseUnassignedFilter(r *http.Request) (unassignedFilter, string) {
	q := r.URL.Query()
	var f unassignedFilter
	hasHost, hasPort, hasKind := q.Has("host"), q.Has("port"), q.Has("kind")
	if hasKind {
		if q.Get("kind") != "file" {
			return f, "kind must be file"
		}
		f.files = true
	}
	if hasHost != hasPort {
		return f, "host and port come together"
	}
	if hasHost {
		if f.files {
			return f, "host and port cannot be combined with kind"
		}
		n, err := strconv.Atoi(q.Get("port"))
		if err != nil || n < 0 || n > 65535 {
			return f, "port must be an integer from 0 to 65535"
		}
		f.host, f.port, f.group = q.Get("host"), n, true
	}
	return f, ""
}
