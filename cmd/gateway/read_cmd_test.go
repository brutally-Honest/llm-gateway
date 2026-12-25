package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// 070 AC17: a stored character that acts on a terminal, or changes the reading order, is an
// escape in the document and reads back as itself.
func TestReadDoc_EscapesTerminalControls(t *testing.T) {
	const title = "a\u202eb\u2066c\u009bd\u007fe\x1bf é 🙂"
	got, err := readDoc("f", map[string]string{"title": title})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range string(bytes.TrimSuffix(got, []byte("\n"))) {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			t.Errorf("the document holds %U", r)
		}
	}
	var back struct{ Title string }
	if err := json.Unmarshal(got, &back); err != nil || back.Title != title {
		t.Errorf("read back %q, %v; want %q", back.Title, err, title)
	}
	if !bytes.Contains(got, []byte("é 🙂")) {
		t.Errorf("plain text is escaped too: %s", got)
	}
}

// 070 AC17: every read command's document starts with its format and version, whatever its
// body is, and stays one valid JSON object.
func TestReadDoc_FormatAndVersionFirst(t *testing.T) {
	for _, c := range []struct {
		body any
		want string
	}{
		{struct {
			A int `json:"a"`
		}{1}, `{"format":"f","version":1,"a":1}` + "\n"},
		{struct{}{}, `{"format":"f","version":1}` + "\n"},
	} {
		got, err := readDoc("f", c.body)
		if err != nil || string(got) != c.want || !json.Valid(got) {
			t.Errorf("readDoc(%v) = %s, %v; want %s", c.body, got, err, c.want)
		}
	}
	if _, err := readDoc("f", []int{1}); err == nil {
		t.Error("a list was taken as a document's body")
	}
}

// 070 AC17: every failure of a read command is one JSON document with a stable code and the
// documented exit code, and nothing on stdin is read; without --json stdout stays empty.
func TestStartRead_ErrorsHaveStableCodes(t *testing.T) {
	good := fixtureStore(t)
	old := t.TempDir()
	s, err := store.Open(old, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(old, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 7"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, store.DBName), []byte("not a database, long enough to be read as one"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := func(ctx context.Context, d deps) int {
		x, code, done := startRead(ctx, d, "demo", "demo [-n N] <id>", func(f *flag.FlagSet) { f.Int("n", 0, "") }, func(x *readRun) string {
			if len(x.args) != 1 {
				return "one id required"
			}
			return ""
		})
		if done {
			return code
		}
		defer x.close()
		switch x.args[0] {
		case "gone":
			return x.failRead(ui.ErrNoSession)
		case "nofile":
			return x.fail(readErrNoFile, "no stored change of that path")
		}
		return x.write("llm-gateway.demo", struct {
			ID   string `json:"id"`
			Year int    `json:"year"`
		}{x.args[0], x.clock().Year()}, func(w io.Writer) { _, _ = fmt.Fprintf(w, "id %s\n", x.args[0]) })
	}
	run := func(dir string, args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := cmd(t.Context(), deps{args: append([]string{"demo"}, args...), stdout: &out, stderr: &errs, stdin: noRead{t},
			now: func() time.Time { return time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC) },
			lookupEnv: func(k string) (string, bool) {
				if k == "GATEWAY_CAPTURE_DIR" {
					return dir, true
				}
				return "", false
			}})
		return code, out.String(), errs.String()
	}
	for _, c := range []struct {
		name, dir string
		args      []string
		code      string
		exit      int
	}{
		{"no argument", good, nil, readErrUsage, exitConfig},
		{"bad flag", good, []string{"-nope", "a"}, readErrUsage, exitConfig},
		{"flag after the argument", good, []string{"a", "-n", "x"}, readErrUsage, exitConfig},
		{"no store", filepath.Join(good, "absent"), []string{"a"}, readErrNoStore, exitRuntime},
		{"old schema", old, []string{"a"}, readErrOldSchema, exitRuntime},
		{"broken store", broken, []string{"a"}, readErrStore, exitRuntime},
		{"no session", good, []string{"gone"}, readErrNoSession, exitRuntime},
		{"no file", good, []string{"nofile"}, readErrNoFile, exitRuntime},
	} {
		code, out, _ := run(c.dir, append(slices.Clone(c.args), "--json")...)
		var doc struct {
			Format  string `json:"format"`
			Version int    `json:"version"`
			Error   struct{ Code, Message string }
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != c.exit || doc.Format != "llm-gateway.error" ||
			doc.Version != 1 || doc.Error.Code != c.code || doc.Error.Message == "" {
			t.Errorf("%s: exit %d, stdout %s (%v); want exit %d and code %s", c.name, code, out, err, c.exit, c.code)
		}
		if code, out, errs := run(c.dir, c.args...); code != c.exit || out != "" || errs == "" {
			t.Errorf("%s without --json: exit %d, stdout %q, stderr %q; want exit %d and only stderr", c.name, code, out, errs, c.exit)
		}
	}
	if code, out, _ := run(good, "a", "-n", "3", "--json"); code != exitOK || out != `{"format":"llm-gateway.demo","version":1,"id":"a","year":2026}`+"\n" {
		t.Errorf("answer: exit %d, %s", code, out)
	}
	if code, out, _ := run(good, "a"); code != exitOK || out != "id a\n" {
		t.Errorf("text: exit %d, %q", code, out)
	}
	if code, out, _ := run(good, "--help"); code != exitOK || out != "Usage: gateway demo [-n N] <id>\n" {
		t.Errorf("help: exit %d, %q", code, out)
	}
}

// 070 AC17: --since counts days as the page's ranges do, from local midnight with today as the
// first day, across a daylight-saving change too.
func TestParseSince(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 27, 15, 4, 5, 0, loc) // two days after the clocks went back
	for v, want := range map[string]time.Time{
		"1d":                   time.Date(2026, 10, 27, 0, 0, 0, 0, loc),
		"7d":                   time.Date(2026, 10, 21, 0, 0, 0, 0, loc),
		"2026-01-02T03:04:05Z": time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	} {
		if got, err := parseSince(v, now); err != nil || !got.Equal(want) {
			t.Errorf("parseSince(%q) = %v, %v; want %v", v, got, err, want)
		}
	}
	for _, v := range []string{"", "d", "0d", "-1d", "1.5d", "7", "7h", "99999999d", "yesterday"} {
		if _, err := parseSince(v, now); err == nil || !strings.Contains(err.Error(), "--since") {
			t.Errorf("parseSince(%q) = %v, want an error naming --since", v, err)
		}
	}
}
