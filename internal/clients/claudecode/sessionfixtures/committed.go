package sessionfixtures

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The keys of the committed sessions.
const (
	CommittedKey = "fixture-id-1"
	noticesKey   = "fx-tasknote"
	sideKey      = "fx-side"
	autoKey      = "fx-auto"
)

// repo is path under the repository's root.
func repo(t testing.TB, path string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("sessionfixtures: cannot find the repository")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", path)
}

func read(t testing.TB, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func glob(t testing.TB, pattern string) []string {
	t.Helper()
	names, err := filepath.Glob(pattern)
	if err != nil || len(names) == 0 {
		t.Fatalf("sessionfixtures: no file %s: %v", pattern, err)
	}
	slices.Sort(names)
	return names
}

func rows[T any](t testing.TB, path string) []T {
	t.Helper()
	sc := bufio.NewScanner(strings.NewReader(string(read(t, path))))
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	var out []T
	for sc.Scan() {
		var r T
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Committed is the session of testdata/sessions/claude-code-task, its stored rows saved as
// they are (with its one call that has no session).
func Committed(t testing.TB, s *store.Store) string {
	t.Helper()
	dir := repo(t, "testdata/sessions/claude-code-task")
	type contentRow struct{ Hash, Data string }
	type exchangeRow struct {
		RequestID       string `json:"request_id"`
		PrincipalID     string `json:"principal_id"`
		Protocol        string `json:"protocol"`
		Client          string `json:"client"`
		Auth            string `json:"auth"`
		Method          string `json:"method"`
		Path            string `json:"path"`
		Query           string `json:"query"`
		RequestHeaders  string `json:"request_headers"`
		ResponseHeaders string `json:"response_headers"`
		Status          int    `json:"status"`
		StartedAt       int64  `json:"started_at"`
		TTFB            *int64 `json:"ttfb_ns"`
		EndedAt         int64  `json:"ended_at"`
		Stream          int    `json:"stream"`
		RequestBody     string `json:"request_body"`
		ResponseBody    string `json:"response_body"`
		Parse           string `json:"parse"`
		SessionKey      string `json:"session_key"`
	}
	type eventRow struct {
		RequestID   string `json:"request_id"`
		Seq         int    `json:"seq"`
		Kind        string `json:"kind"`
		Source      string `json:"source"`
		Partial     int    `json:"partial"`
		ContentHash string `json:"content_hash"`
		ToolCallID  string `json:"tool_call_id"`
		Payload     string `json:"payload"`
	}
	data := map[string][]byte{}
	var contents []core.Content
	for _, c := range rows[contentRow](t, filepath.Join(dir, "content.jsonl")) {
		data[c.Hash] = []byte(c.Data)
		contents = append(contents, core.Content{Hash: c.Hash, Bytes: []byte(c.Data)})
	}
	events := map[string][]core.StoredEvent{}
	for _, e := range rows[eventRow](t, filepath.Join(dir, "events.jsonl")) {
		events[e.RequestID] = append(events[e.RequestID], core.StoredEvent{Seq: e.Seq, Kind: core.EventKind(e.Kind),
			Source: core.Source(e.Source), Partial: e.Partial != 0, ContentHash: e.ContentHash,
			ToolCallID: e.ToolCallID, Payload: []byte(e.Payload)})
	}
	header := func(v string) http.Header {
		h := http.Header{}
		if err := json.Unmarshal([]byte(v), &h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	for _, r := range rows[exchangeRow](t, filepath.Join(dir, "exchanges.jsonl")) {
		ex := &core.Exchange{RequestID: r.RequestID, PrincipalID: r.PrincipalID, Protocol: r.Protocol, Client: r.Client,
			Auth: core.AuthKind(r.Auth), SessionKey: r.SessionKey, Method: r.Method, Path: r.Path, Query: r.Query,
			RequestHeader: header(r.RequestHeaders), ResponseHeader: header(r.ResponseHeaders), Status: r.Status,
			Start: time.Unix(0, r.StartedAt).UTC(), End: time.Unix(0, r.EndedAt).UTC(), Stream: r.Stream != 0,
			Request: body(data[r.RequestBody]), Response: body(data[r.ResponseBody])}
		if r.TTFB != nil {
			ex.TTFB, ex.HasTTFB = time.Duration(*r.TTFB), true
		}
		if err := s.SaveExchange(t.Context(), ex); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveParse(t.Context(), r.RequestID, r.PrincipalID, core.ParseStatus(r.Parse),
			events[r.RequestID], contents); err != nil {
			t.Fatal(err)
		}
		contents = nil // stored once is enough
	}
	return ID(claudecode.Name, CommittedKey)
}

const sseType = "text/event-stream; charset=utf-8"

// upstream is a recorded answer of the Messages API.
func upstream(t testing.TB, name string) []byte {
	t.Helper()
	return read(t, repo(t, "internal/protocols/anthropic/testdata/"+name))
}

// TaskNotifications is the captured session of the profile's task_notifications folder:
// hooks and calls in the order the client sent them.
func TaskNotifications(t testing.TB, s *store.Store) string {
	t.Helper()
	calls := 0
	for i, name := range glob(t, repo(t, "internal/clients/claudecode/testdata/task_notifications/*.json")) {
		b := []byte(strings.ReplaceAll(string(read(t, name)), `"SESSION"`, `"`+noticesKey+`"`))
		when := at(float64(10 * i))
		if strings.Contains(filepath.Base(name), "-hook-") {
			Hook(t, s, int64(i+1), when, b)
			continue
		}
		calls++
		answer := "stream.sse"
		if calls == 1 {
			answer = "tool_turn/response.sse"
		}
		Save(t, s, Exchange{ID: "fx-tasknote-" + filepath.Base(name), Key: noticesKey, Start: when, End: when.Add(2 * time.Second),
			Query: "beta=true", Request: b, Response: upstream(t, answer), ResponseContentType: sseType})
	}
	return ID(claudecode.Name, noticesKey)
}

// SideCalls is the profile's side_calls folder: turns, an away summary (which fails in mid
// stream) and a prompt suggestion.
func SideCalls(t testing.TB, s *store.Store) string {
	t.Helper()
	for i, name := range glob(t, repo(t, "internal/clients/claudecode/testdata/side_calls/*.json")) {
		answer := "stream.sse"
		if i == 1 {
			answer = "error/stream_error.sse"
		}
		when := at(float64(10 * i))
		Save(t, s, Exchange{ID: "fx-side-" + filepath.Base(name), Key: sideKey, Start: when, End: when.Add(2 * time.Second),
			Query: "beta=true", Request: read(t, name), Response: upstream(t, answer), ResponseContentType: sseType})
	}
	return ID(claudecode.Name, sideKey)
}

// AutoMode is one session of the profile's auto_mode folder: "one_classifier",
// "two_classifiers" or "two_classifiers_new_title". Two of them in one store share a key,
// so give each its own store.
func AutoMode(t testing.TB, s *store.Store, folder string) string {
	t.Helper()
	i := 0
	for _, name := range glob(t, repo(t, "internal/clients/claudecode/testdata/auto_mode/"+folder+"/[0-9][0-9]-*.json")) {
		if strings.Contains(filepath.Base(name), ".answer.") {
			continue
		}
		base := strings.TrimSuffix(name, ".json")
		e := Exchange{ID: "fx-auto-" + filepath.Base(base), Key: autoKey, Start: at(float64(10 * i)), Query: "beta=true",
			Request: read(t, name)}
		e.End = e.Start.Add(2 * time.Second)
		if b, err := os.ReadFile(base + ".answer.sse"); err == nil {
			e.Response, e.ResponseContentType = b, sseType
		} else {
			e.Response = read(t, base+".answer.json")
		}
		if strings.Contains(filepath.Base(base), "quota") {
			e.Status = http.StatusTooManyRequests
		}
		Save(t, s, e)
		i++
	}
	return ID(claudecode.Name, autoKey)
}
