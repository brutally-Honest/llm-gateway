package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// unpack writes the tar.gz at src into a new folder.
func unpack(t *testing.T, src string) string {
	t.Helper()
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return dir
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, filepath.Clean("/"+h.Name))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Spec 078 AC9 and AC10, on a store that the real 1.3.0 wrote: every session fixture, file
// copies, 10,000 connections, a damaged and a missing body, and two long conversations. After
// the conversion every content reads back the same bytes, or is still not stored, and every
// session page and export is the same, byte for byte.
//
// testdata/store_v1_3_0.tar.gz was written by the v1.3.0 tag's own store code, with the fixtures
// and seeds of this folder. It is never written again.
func TestOldStore_ReadsTheSameAfterTheConversion(t *testing.T) {
	t.Setenv("HOME", sessionfixtures.Home)
	registerCostBooks()
	adapters, _ := registered()
	cfg, _, ok := loadConfig(zap.NewNop(), "", func(string) (string, bool) { return "", false }, adapters)
	if !ok {
		t.Fatal("no default config")
	}
	dir := unpack(t, "testdata/store_v1_3_0.tar.gz")
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	column := func(q string) []string {
		t.Helper()
		rows, err := db.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if v := column(`PRAGMA user_version`); v[0] != "9" {
		t.Fatalf("the old store has schema %s, want 9", v[0])
	}
	hashes := column(`SELECT hash FROM content ORDER BY hash`)
	bodies := column(`SELECT DISTINCT c.hash FROM exchanges e JOIN content c ON c.hash = e.request_body
		WHERE c.location = 'blob' AND e.session_key LIKE 's078-%' ORDER BY c.size`)
	blob := func(h string) string { return filepath.Join(dir, "blobs", h[:2], h[2:]) }
	if err := os.Remove(blob(bodies[5])); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blob(bodies[9]), []byte("not what it was"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := store.Open(dir, zap.NewNop()) // the upgrade
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	type shown struct {
		content map[string]string
		pages   [][]byte
		exports map[string][]byte
	}
	look := func() shown {
		t.Helper()
		r, err := store.OpenReader(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		out := shown{content: map[string]string{}, exports: map[string][]byte{}}
		for _, h := range hashes {
			b, err := r.Content(h)
			switch {
			case errors.Is(err, store.ErrContentUnavailable):
				out.content[h] = "not stored"
			case err != nil:
				t.Fatal(err)
			case store.ContentHash(b) != h:
				t.Errorf("content %s reads as other bytes", h)
			default:
				out.content[h] = "ok"
			}
		}
		out.pages = uiBodies(t, r, claudecode.Profile{})
		for _, key := range column(`SELECT DISTINCT session_key FROM exchanges WHERE session_key IS NOT NULL`) {
			for _, f := range []string{export.FormatJSON, export.FormatMarkdown} {
				file, err := ui.Export(t.Context(), r, viewSettings(cfg), sessionURLID("local", "claude-code", key), export.Options{Format: f, Diffs: true})
				if err != nil {
					t.Fatal(err)
				}
				out.exports[key+" "+f] = file.Body
			}
		}
		return out
	}
	before := look()
	res, err := s.ConvertBodies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if res.Converted < 20 || res.Skipped != 0 {
		t.Errorf("result %+v, want most of the long conversations as deltas", res)
	}
	after := look()
	lost := 0
	for h, was := range before.content {
		if was != "ok" {
			lost++
		}
		if after.content[h] != was {
			t.Errorf("content %s was %q and is %q", h, was, after.content[h])
		}
	}
	if lost != 2 {
		t.Errorf("%d contents were not readable before, want the two harmed ones", lost)
	}
	if len(before.pages) != len(after.pages) || len(before.pages) < 20 {
		t.Fatalf("%d pages before, %d after", len(before.pages), len(after.pages))
	}
	for i := range before.pages {
		if !bytes.Equal(before.pages[i], after.pages[i]) {
			t.Errorf("page %d differs: %s", i, firstDifference(string(after.pages[i]), string(before.pages[i])))
		}
	}
	for name, was := range before.exports {
		if !bytes.Equal(was, after.exports[name]) {
			t.Errorf("export %s differs: %s", name, firstDifference(string(after.exports[name]), string(was)))
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "blobs", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	deltas := 0
	for _, f := range files {
		if strings.HasSuffix(f, ".delta") {
			deltas++
		}
	}
	if deltas != res.Converted {
		t.Errorf("%d delta files for %d bodies", deltas, res.Converted)
	}
}

// Spec 078 AC9: a gateway started on a store of 1.3.0 makes its older calls smaller by itself,
// some time after the start. Stopped in the middle it stops cleanly, and the next one goes on.
func TestRun_MakesOlderCallsSmaller(t *testing.T) {
	old := convertDelay
	convertDelay = 20 * time.Millisecond
	t.Cleanup(func() { convertDelay = old })
	dir := unpack(t, "testdata/store_v1_3_0.tar.gz")
	for {
		g, _ := startCapturing(t, captureEnv(dir, jsonUpstream(t), nil), nil)
		time.Sleep(700 * time.Millisecond) // the quiet time, and some bodies
		if code := g.stop(); code != exitOK {
			t.Fatalf("exit = %d", code)
		}
		r, err := store.OpenReader(dir)
		if err != nil {
			t.Fatal(err)
		}
		done, total, err := r.WithContext(t.Context()).BodyCounts()
		_ = r.Close()
		if err != nil || total < 40 {
			t.Fatalf("BodyCounts = %d of %d, %v", done, total, err)
		}
		if done == total {
			break
		}
		if done == 0 {
			t.Fatal("nothing was converted while the gateway ran")
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "blobs", "*", "*.delta"))
	if err != nil || len(files) < 20 {
		t.Errorf("%d deltas, %v", len(files), err)
	}
}
