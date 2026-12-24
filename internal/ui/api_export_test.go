package ui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// exportSeed stores one exchange for session key and the file changes in specs, each at a
// time inside the session, and returns the session id. A spec with a nil before or after
// stores no copy for it.
type changeSpec struct {
	path   string
	change core.FileChange
	before []byte
	after  []byte
	size   int64 // -1: len(after)
}

func exportSeed(t *testing.T, e *apiEnv, key string, specs []changeSpec) string {
	t.Helper()
	ex := &core.Exchange{
		RequestID: "x-" + key, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "cc",
		Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: key,
		Start: baseTime.Add(time.Second),
	}
	ex.End = ex.Start.Add(3 * time.Second)
	if err := e.s.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: key}
	var effs []core.Effect
	var copies [][]byte
	for i, sp := range specs {
		ef := core.Effect{Kind: core.EffectFileChange, At: baseTime.Add(time.Second + time.Duration(i+1)*50*time.Millisecond),
			Principal: id.Principal, Client: id.Client, SessionKey: key, Root: "/w", Path: sp.path,
			Change: sp.change, Size: int64(len(sp.after)), Mode: "git"}
		if sp.size > 0 {
			ef.Size = sp.size
		}
		if sp.after != nil {
			ef.AfterHash = store.ContentHash(sp.after)
			copies = append(copies, sp.after)
		}
		if sp.before != nil {
			ef.BeforeHash = store.ContentHash(sp.before)
			copies = append(copies, sp.before)
		}
		effs = append(effs, ef)
	}
	if err := e.s.SaveCheckpoint(t.Context(), id, store.Checkpoint{Effects: effs, Copies: copies}); err != nil {
		t.Fatal(err)
	}
	return encodeID(t, id.Principal, id.Client, id.Key)
}

func (e *apiEnv) export(t *testing.T, sid string, opts export.Options) ExportFile {
	t.Helper()
	r, err := store.OpenReader(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	f, err := exportAt(t.Context(), r, ViewSettings{}, sid, opts, baseTime.Add(100*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func exportDiffs(t *testing.T, f ExportFile) map[string]export.DiffEntry {
	t.Helper()
	var d struct {
		Diffs export.DiffSet `json:"diffs"`
	}
	if err := json.Unmarshal(f.Body, &d); err != nil {
		t.Fatal(err)
	}
	out := map[string]export.DiffEntry{}
	for _, it := range d.Diffs.Items {
		out[it.Path] = it
	}
	if len(out) != len(d.Diffs.Items) {
		t.Fatalf("duplicate paths in %+v", d.Diffs.Items)
	}
	return out
}

func TestExport_DiffStatuses(t *testing.T) {
	e := newAPIEnv(t)
	v1, v2 := []byte("one\ntwo\nthree\n"), []byte("one\nTWO\nthree\n")
	gone := []byte(bigText("gone")) // over store.InlineMax: lives in a blob file
	sid := exportSeed(t, e, "s1", []changeSpec{
		{path: "/w/ok.txt", change: core.FileModified, before: v1, after: v2},
		{path: "/w/new.txt", change: core.FileCreated, after: v1},
		{path: "/w/del.txt", change: core.FileDeleted, before: v1},
		{path: "/w/nb.txt", change: core.FileModified, after: v2},
		{path: "/w/img.png", change: core.FileCreated},
		{path: "/w/bin.dat", change: core.FileCreated, after: []byte("a\x00b")},
		{path: "/w/bad.txt", change: core.FileCreated, after: []byte("a\xffb")},
		{path: "/w/gone.txt", change: core.FileCreated, after: gone},
	})
	if err := os.Remove(blobPath(e.dir, store.ContentHash(gone))); err != nil {
		t.Fatal(err)
	}
	f := e.export(t, sid, export.Options{Format: "json", Diffs: true})
	got := exportDiffs(t, f)
	want := map[string]string{
		"/w/ok.txt": "ok", "/w/new.txt": "ok", "/w/del.txt": "ok", "/w/nb.txt": "no_before", "/w/img.png": "no_copy",
		"/w/bin.dat": "binary", "/w/bad.txt": "binary", "/w/gone.txt": "unreadable",
	}
	for p, st := range want {
		if got[p].Status != st {
			t.Errorf("%s: status %q (%q), want %q", p, got[p].Status, got[p].Note, st)
		}
		if st != "ok" && got[p].Note == "" {
			t.Errorf("%s: no note", p)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d entries, want %d", len(got), len(want))
	}
	if d := got["/w/ok.txt"].Diff; d != "@@ -1,3 +1,3 @@\n one\n-two\n+TWO\n three\n" {
		t.Errorf("ok diff = %q", d)
	}
	if d := got["/w/new.txt"].Diff; !strings.Contains(d, "+one") || strings.Contains(d, "\n-") {
		t.Errorf("created diff = %q", d)
	}
	if d := got["/w/del.txt"].Diff; !strings.Contains(d, "-one") || strings.Contains(d, "\n+") {
		t.Errorf("deleted diff = %q", d)
	}
	if !f.Incomplete || !bytes.Contains(f.Body, []byte(`"incomplete": true`)) {
		t.Error("an unreadable copy must make the export incomplete")
	}
	md := e.export(t, sid, export.Options{Diffs: true})
	if !md.Incomplete || !bytes.Contains(md.Body, []byte("## File diffs")) || !bytes.Contains(md.Body, []byte("```diff")) {
		t.Errorf("markdown:\n%s", md.Body)
	}
	if plain := e.export(t, sid, export.Options{}); bytes.Contains(plain.Body, []byte("File diffs")) {
		t.Error("diffs included without the option")
	}
}

func TestExport_PerCopyAndTotalLimits(t *testing.T) {
	e := newAPIEnv(t)
	oldC, oldB := exportCopyMax, exportDiffBudget
	exportCopyMax, exportDiffBudget = 100, 100
	t.Cleanup(func() { exportCopyMax, exportDiffBudget = oldC, oldB })
	big := []byte(strings.Repeat("x", 101))
	small := []byte("small\n")
	lines := []byte(strings.Repeat("a line of text\n", 6)) // 90 bytes: fits a copy, its diff does not fit the budget
	sid := exportSeed(t, e, "s2", []changeSpec{
		{path: "/w/bigafter", change: core.FileCreated, after: big},
		{path: "/w/bigbefore", change: core.FileModified, before: big, after: small},
		{path: "/w/first", change: core.FileCreated, after: lines},
		{path: "/w/second", change: core.FileCreated, after: small},
		{path: "/w/third", change: core.FileDeleted, before: small},
	})
	f := e.export(t, sid, export.Options{Format: "json", Diffs: true})
	got := exportDiffs(t, f)
	for p, st := range map[string]string{"/w/bigafter": "too_big", "/w/bigbefore": "too_big", "/w/first": "ok", "/w/second": "limit", "/w/third": "limit"} {
		if got[p].Status != st {
			t.Errorf("%s = %q, want %q", p, got[p].Status, st)
		}
	}
	if f.Incomplete {
		t.Error("limits are not unreadable content")
	}
	var d struct{ Diffs export.DiffSet }
	_ = json.Unmarshal(f.Body, &d)
	if !d.Diffs.LimitHit || d.Diffs.LimitBytes != 100 {
		t.Errorf("limit = %+v", d.Diffs)
	}
	md := e.export(t, sid, export.Options{Diffs: true})
	if !bytes.Contains(md.Body, []byte("diff limit of 100 bytes was hit: 2 file changes")) {
		t.Errorf("markdown lacks the limit line:\n%s", md.Body)
	}
}

func TestExportRoute_HeadersErrorsAndSameBytes(t *testing.T) {
	e := newAPIEnv(t)
	sid := exportSeed(t, e, "s3", []changeSpec{
		{path: "/w/a.txt", change: core.FileModified, before: []byte("a\n"), after: []byte("b\n")},
	})
	base := "/api/sessions/" + sid + "/export"
	for q, h := range map[string][3]string{
		"":                         {"text/markdown; charset=utf-8", ".md", ""},
		"?format=markdown&diffs=0": {"text/markdown; charset=utf-8", ".md", ""},
		"?format=json":             {"application/json; charset=utf-8", ".json", ""},
		"?format=json&diffs=1":     {"application/json; charset=utf-8", ".json", "diffs"},
		"?diffs=1":                 {"text/markdown; charset=utf-8", ".md", "diffs"},
	} {
		rec := e.get(base + q)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", q, rec.Code, rec.Body)
		}
		hd := rec.Header()
		cd := hd.Get("Content-Disposition")
		if hd.Get("Content-Type") != h[0] || hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Cache-Control") != "no-store" ||
			!strings.HasPrefix(cd, `attachment; filename="session-cc-s3-`) || !strings.HasSuffix(cd, h[1]+`"`) {
			t.Errorf("%s: headers = %v", q, hd)
		}
		r, err := store.OpenReader(e.dir)
		if err != nil {
			t.Fatal(err)
		}
		opts := export.Options{Format: "markdown", Diffs: strings.Contains(q, "diffs=1")}
		if strings.Contains(q, "json") {
			opts.Format = "json"
		}
		f, err := exportAt(t.Context(), r, ViewSettings{}, sid, opts, baseTime.Add(100*time.Second))
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(f.Body, rec.Body.Bytes()) || !strings.Contains(cd, f.Name) {
			t.Errorf("%s: route and Export differ", q)
		}
	}
	for _, q := range []string{"?format=pdf", "?diffs=yes", "?diffs=2", "?diffs=", "?format=JSON", "?format=json&diffs=true"} {
		for _, id := range []string{sid, encodeID(t, "local", "cc", "nope")} {
			rec := e.get("/api/sessions/" + id + "/export" + q)
			if q == "?diffs=" { // an empty value is the default
				if id == sid && rec.Code != 200 {
					t.Errorf("%s = %d", q, rec.Code)
				}
				continue
			}
			wantEnvelope(t, rec, http.StatusBadRequest, "bad_request")
		}
	}
	wantEnvelope(t, e.get("/api/sessions/"+encodeID(t, "local", "cc", "nope")+"/export"), http.StatusNotFound, "not_found")
	wantEnvelope(t, e.get("/api/sessions/!!!/export"), http.StatusNotFound, "not_found")
	if rec := do(t, e.h, "POST", base, nil); rec.Code == http.StatusOK {
		t.Errorf("POST = %d", rec.Code)
	}
}

func TestExportRoute_FileNameSafeForHostileKeys(t *testing.T) {
	e := newAPIEnv(t)
	for i, key := range []string{"../../etc/passwd", `"; x=`, "a\nb", "日本語", ".hidden", strings.Repeat("k", 500), "x`<script>"} {
		sid := exportSeed(t, e, key, nil)
		rec := e.get("/api/sessions/" + sid + "/export?format=json")
		if rec.Code != 200 {
			t.Fatalf("key %d: %d %s", i, rec.Code, rec.Body)
		}
		cd := rec.Header().Get("Content-Disposition")
		name := strings.TrimSuffix(strings.TrimPrefix(cd, `attachment; filename="`), `"`)
		if len(name) > 100 || strings.ContainsAny(name, "\"/\\\n\r;. ") && !strings.HasSuffix(name, ".json") ||
			strings.HasPrefix(name, ".") || strings.Count(name, ".") != 1 || !strings.HasPrefix(name, "session-cc-") {
			t.Errorf("key %q: Content-Disposition = %q", key, cd)
		}
		for _, c := range []byte(name) {
			if c >= 0x80 || c < 0x20 {
				t.Errorf("non-ASCII in %q", name)
			}
		}
	}
}
