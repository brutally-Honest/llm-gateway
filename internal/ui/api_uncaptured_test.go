package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Spec 051 AC21, E14: /api/uncaptured counts the runs since a time from the file the
// gateway was given, and says "not known" when it was given none.
func TestUncaptured_CountsSinceAndSaysWhenUnknown(t *testing.T) {
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	q := "/api/uncaptured?since=" + since.Format(time.RFC3339)

	// no path: not known, so the page shows nothing rather than a 0 it cannot vouch for
	rec := do(t, newRouter(Deps{Addr: addr}), "GET", q, nil)
	if rec.Code != 200 || rec.Body.String() != `{"known":false,"count":0}`+"\n" {
		t.Fatalf("no path: %d %s", rec.Code, rec.Body)
	}

	// a path whose file does not exist yet: known, zero runs
	path := filepath.Join(t.TempDir(), "uncaptured-runs")
	h := newRouter(Deps{Addr: addr, UncapturedRuns: path})
	if rec := do(t, h, "GET", q, nil); rec.Body.String() != `{"known":true,"count":0}`+"\n" {
		t.Fatalf("no file: %s", rec.Body)
	}

	// one run before the range and two inside it: two count
	body := ""
	for _, at := range []time.Time{since.Add(-time.Hour), since.Add(time.Hour), since.Add(2 * time.Hour)} {
		body += strconv.FormatInt(at.Unix(), 10) + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, h, "GET", q, nil); rec.Body.String() != `{"known":true,"count":2}`+"\n" {
		t.Fatalf("two in range: %s", rec.Body)
	}

	// a file that cannot be read (a directory here): not known, never an error page
	h = newRouter(Deps{Addr: addr, UncapturedRuns: t.TempDir()})
	if rec := do(t, h, "GET", q, nil); rec.Code != 200 || rec.Body.String() != `{"known":false,"count":0}`+"\n" {
		t.Fatalf("unreadable: %d %s", rec.Code, rec.Body)
	}

	// a bad since is a 400, like /api/today
	wantEnvelope(t, do(t, h, "GET", "/api/uncaptured?since=yesterday", nil), 400, "bad_request")
}
