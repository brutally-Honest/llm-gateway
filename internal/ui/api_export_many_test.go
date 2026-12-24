package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

func (e *apiEnv) exportMany(t *testing.T, ids []string, opts export.Options) (ExportFile, error) {
	t.Helper()
	r, err := store.OpenReader(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	return exportManyAt(t.Context(), r, ViewSettings{}, ids, opts, baseTime.Add(100*time.Second))
}

func manyQuery(ids []string, extra string) string {
	q := url.Values{"id": ids}.Encode()
	if extra != "" {
		q += "&" + extra
	}
	return "/api/sessions/export?" + q
}

// spec 060 AC21, E8: several sessions in one file, in the order given, a repeat once; the
// Markdown carries the warning once and each session's own document after it.
func TestExportMany_OrderRepeatsAndBodies(t *testing.T) {
	e := newAPIEnv(t)
	a := exportSeed(t, e, "first", []changeSpec{{path: "/w/a.txt", change: core.FileModified, before: []byte("a\n"), after: []byte("A\n")}})
	b := exportSeed(t, e, "second", nil)
	f, err := e.exportMany(t, []string{b, a, b}, export.Options{})
	if err != nil {
		t.Fatal(err)
	}
	md := string(f.Body)
	if strings.Count(md, export.Warning) != 1 || !strings.HasPrefix(md, export.Warning+"\n\n") {
		t.Errorf("warning not once at the top:\n%s", md)
	}
	if !strings.Contains(md, "This file holds 2 sessions") {
		t.Errorf("count line missing:\n%s", md)
	}
	ib, ia := strings.Index(md, "Session 1 of 2: `"+b+"`"), strings.Index(md, "Session 2 of 2: `"+a+"`")
	if ib < 0 || ia < ib {
		t.Errorf("order = %d, %d, want second then first", ib, ia)
	}
	single := e.export(t, a, export.Options{})
	body := strings.TrimPrefix(string(single.Body), export.Warning+"\n\n")
	if !strings.Contains(md, body) {
		t.Error("a session's part differs from its own export after the warning")
	}
	if !strings.HasPrefix(f.Name, "sessions-2-") || !strings.HasSuffix(f.Name, ".md") || f.ContentType != "text/markdown; charset=utf-8" {
		t.Errorf("name %q, type %q", f.Name, f.ContentType)
	}

	j, err := e.exportMany(t, []string{a, b}, export.Options{Format: "json", Diffs: true})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Format     string `json:"format"`
		Version    int    `json:"version"`
		Warning    string `json:"warning"`
		Incomplete bool   `json:"incomplete"`
		Sessions   []struct {
			SessionID string          `json:"session_id"`
			Session   json.RawMessage `json:"session"`
			Diffs     *export.DiffSet `json:"diffs"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(j.Body, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Format != export.JSONManyFormat || doc.Version != 1 || doc.Warning != export.JSONWarning || doc.Incomplete ||
		len(doc.Sessions) != 2 || doc.Sessions[0].SessionID != a || doc.Sessions[1].SessionID != b {
		t.Fatalf("doc = %+v", doc)
	}
	if d := doc.Sessions[0].Diffs; d == nil || len(d.Items) != 1 || d.Items[0].Status != export.StatusOK {
		t.Errorf("first diffs = %+v", d)
	}
	if d := doc.Sessions[1].Diffs; d == nil || d.Items == nil || len(d.Items) != 0 {
		t.Errorf("second diffs = %+v, want an empty list", d)
	}
}

// spec 060 AC22: the sessions share one diff budget.
func TestExportMany_SharedDiffBudget(t *testing.T) {
	e := newAPIEnv(t)
	old := exportDiffBudget
	exportDiffBudget = 60
	t.Cleanup(func() { exportDiffBudget = old })
	lines := []byte(strings.Repeat("a line of text\n", 5)) // a 75+ byte diff: uses the budget
	a := exportSeed(t, e, "a", []changeSpec{{path: "/w/a", change: core.FileCreated, after: lines}})
	b := exportSeed(t, e, "b", []changeSpec{{path: "/w/b", change: core.FileCreated, after: []byte("b\n")}})
	f, err := e.exportMany(t, []string{a, b}, export.Options{Format: "json", Diffs: true})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Sessions []struct {
			Diffs export.DiffSet `json:"diffs"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(f.Body, &doc); err != nil {
		t.Fatal(err)
	}
	if s := doc.Sessions[0].Diffs; s.Items[0].Status != export.StatusOK || s.LimitHit {
		t.Errorf("first = %+v", s)
	}
	if s := doc.Sessions[1].Diffs; s.Items[0].Status != export.StatusLimit || !s.LimitHit {
		t.Errorf("second = %+v, want the shared budget spent", s)
	}
}

// spec 060 AC21: no id or too many is ErrTooManySessions; an unknown one names its place.
func TestExportMany_Errors(t *testing.T) {
	e := newAPIEnv(t)
	a := exportSeed(t, e, "a", nil)
	if _, err := e.exportMany(t, nil, export.Options{}); !errors.Is(err, ErrTooManySessions) {
		t.Errorf("no id: %v", err)
	}
	many := make([]string, 0, 21)
	for i := range 21 {
		many = append(many, encodeID(t, "local", "cc", fmt.Sprint("k", i)))
	}
	if _, err := e.exportMany(t, many, export.Options{}); !errors.Is(err, ErrTooManySessions) {
		t.Errorf("21 ids: %v", err)
	}
	if _, err := e.exportMany(t, []string{a, a, a}, export.Options{}); err != nil {
		t.Errorf("one id three times: %v", err)
	}
	_, err := e.exportMany(t, []string{a, encodeID(t, "local", "cc", "nope")}, export.Options{})
	var none NoSessionError
	if !errors.As(err, &none) || none.N != 2 || !errors.Is(err, ErrNoSession) {
		t.Errorf("unknown second: %v", err)
	}
}

// spec 060 AC21, AC3, AC4: the route's headers and errors, and its bytes are ExportMany's.
func TestExportManyRoute_HeadersErrorsAndSameBytes(t *testing.T) {
	e := newAPIEnv(t)
	a := exportSeed(t, e, "a", []changeSpec{{path: "/w/a", change: core.FileModified, before: []byte("1\n"), after: []byte("2\n")}})
	b := exportSeed(t, e, "../../b\"; x=", nil)
	for _, extra := range []string{"", "format=json", "format=json&diffs=1", "diffs=1"} {
		rec := e.get(manyQuery([]string{a, b}, extra))
		if rec.Code != http.StatusOK {
			t.Fatalf("%q = %d %s", extra, rec.Code, rec.Body)
		}
		opts := export.Options{Diffs: strings.Contains(extra, "diffs=1")}
		if strings.Contains(extra, "json") {
			opts.Format = "json"
		}
		f, err := e.exportMany(t, []string{a, b}, opts)
		if err != nil {
			t.Fatal(err)
		}
		hd := rec.Header()
		if !bytes.Equal(rec.Body.Bytes(), f.Body) || hd.Get("Content-Type") != f.ContentType ||
			hd.Get("Content-Disposition") != `attachment; filename="`+f.Name+`"` ||
			hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Cache-Control") != "no-store" {
			t.Errorf("%q: headers %v or bytes differ", extra, hd)
		}
		if i := strings.IndexFunc(f.Name, func(c rune) bool {
			return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789-.", c)
		}); i >= 0 {
			t.Errorf("file name %q holds %q", f.Name, f.Name[i])
		}
	}
	nope := encodeID(t, "local", "cc", "nope")
	many := make([]string, 0, 21)
	for i := range 21 {
		many = append(many, encodeID(t, "local", "cc", fmt.Sprint("k", i)))
	}
	for _, path := range []string{
		"/api/sessions/export", manyQuery([]string{a}, "format=pdf"), manyQuery([]string{nope}, "diffs=yes"),
		manyQuery(many, ""),
	} {
		wantEnvelope(t, e.get(path), http.StatusBadRequest, "bad_request")
	}
	rec := e.get(manyQuery([]string{a, nope}, ""))
	wantEnvelope(t, rec, http.StatusNotFound, "not_found")
	if !strings.Contains(rec.Body.String(), "session 2 of the export") {
		t.Errorf("404 body = %s", rec.Body)
	}
	if rec := e.get(manyQuery([]string{a, a}, "")); rec.Code != http.StatusOK {
		t.Errorf("a repeated id = %d", rec.Code)
	}
}
