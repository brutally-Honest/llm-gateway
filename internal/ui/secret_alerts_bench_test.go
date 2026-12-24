package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/secretscan/secretscantest"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The store of BenchmarkSecretAlerts500: every request sends the whole history again, as a
// client does, and every call answers the tool call of the one before with
// secretBenchResult bytes of text. One session in ten reads a .env file, and one in ten has
// an AWS key at the end of a result.
const (
	secretBenchCalls  = 20
	secretBenchResult = 8 << 10
)

func seedSecretBench(b *testing.B, s *store.Store) {
	b.Helper()
	r := rand.New(rand.NewPCG(63, 63))
	words := strings.Fields("func return error value the request header token response config := == nil { } ( ) data line test file path sk key id row")
	text := func(n int) string {
		var sb strings.Builder
		for sb.Len() < n {
			sb.WriteString(words[r.IntN(len(words))])
			sb.WriteByte(" \n"[r.IntN(8)/7])
		}
		return sb.String()
	}
	key := secretscantest.Value(awsKeyFormat, 63)
	for si := range benchSessions {
		sess := fmt.Sprintf("s%03d", si)
		var history []core.StoredEvent
		for i := range secretBenchCalls {
			start := baseTime.Add(time.Duration(si*secretBenchCalls+i) * time.Second)
			ex := &core.Exchange{RequestID: fmt.Sprintf("%s-%02d", sess, i), PrincipalID: core.PrincipalLocal, Protocol: "test",
				Client: oracleClient, Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
				SessionKey: sess, Start: start, End: start.Add(500 * time.Millisecond)}
			if err := s.SaveExchange(b.Context(), ex); err != nil {
				b.Fatal(err)
			}
			var contents []core.Content
			keep := func(v any) string {
				raw, _ := json.Marshal(v)
				h := store.ContentHash(raw)
				contents = append(contents, core.Content{Hash: h, Bytes: raw})
				return h
			}
			add := func(e core.StoredEvent, payload any) {
				e.Payload, _ = json.Marshal(payload)
				history = append(history, e)
			}
			say := func(role string, blocks ...map[string]string) {
				add(core.StoredEvent{Kind: core.KindMessage, ContentHash: keep([]any{role, blocks})}, map[string]any{"role": role, "blocks": blocks})
			}
			said := func(text string) map[string]string {
				return map[string]string{"type": "text", "hash": keep(map[string]string{"type": "text", "text": text})}
			}
			if i > 0 {
				out := text(secretBenchResult)
				if i == 5 && si%10 == 5 {
					out += "\nid " + key
				}
				id := fmt.Sprintf("%s-t%02d", sess, i-1)
				h := keep(out)
				say("user", map[string]string{"type": "tool_result", "tool_call_id": id, "hash": h})
				add(core.StoredEvent{Kind: core.KindToolResult, ToolCallID: id, ContentHash: h}, map[string]bool{"is_error": false})
			}
			if i%5 == 0 {
				say("user", said(fmt.Sprintf("Prompt %d of %s.", i/5, sess)))
			}
			file := fmt.Sprintf("/w/src/file%02d.go", i)
			if i == 3 && si%10 == 0 {
				file = "/w/.env"
			}
			id := fmt.Sprintf("%s-t%02d", sess, i)
			h := keep(map[string]string{"file_path": file})
			say("assistant", said(fmt.Sprintf("Reply %d.", i)), map[string]string{"type": "tool_call", "tool_call_id": id, "hash": h})
			add(core.StoredEvent{Kind: core.KindToolCall, ToolCallID: id, ContentHash: h}, map[string]string{"name": "Read", "id": id})

			evs := append([]core.StoredEvent{{Kind: core.KindRequest, Payload: []byte(`{"model":"m1"}`)}}, history...)
			for n := range evs {
				evs[n].Seq = n
			}
			if err := s.SaveParse(b.Context(), ex.RequestID, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkSecretAlerts500 is the measurement of spec 063 AC9, not a behaviour test: 500
// sessions of 20 calls with 8 KiB tool results, alerts off and on. list-cold is the list
// with nothing cached (its rows are pending, their facts are built behind it), list-cached
// the list with every fact in memory, first-view one session's page with nothing cached,
// and facts one session's list row, which the background pass builds for every session.
func BenchmarkSecretAlerts500(b *testing.B) {
	dir := b.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	seedSecretBench(b, s)
	r, err := store.OpenReader(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	rows, err := r.WithContext(b.Context()).SessionPage(nil, benchSessions)
	if err != nil {
		b.Fatal(err)
	}
	on, err := secretscan.New(secretscan.Options{})
	if err != nil {
		b.Fatal(err)
	}
	for _, mode := range []struct {
		name  string
		rules *secretscan.Rules
	}{{"off", nil}, {"on", on}} {
		deps := func() Deps {
			return Deps{Addr: addr, Reader: r, Rules: secretClients(), Secrets: mode.rules,
				Digests: newDigestCache(1000), Timelines: NewTimelineCache(context.Background(), nil), Now: func() time.Time { return baseTime.Add(24 * time.Hour) }}
		}
		get := func(h http.Handler, path string) string {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("GET", "http://"+addr+path, nil))
			if rec.Code != http.StatusOK {
				b.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
			}
			return rec.Body.String()
		}
		const list = "/api/sessions?limit=50"
		b.Run("list-cold/"+mode.name, func(b *testing.B) {
			for range b.N {
				d := deps()
				get(Handler(d), list)
				b.StopTimer()
				d.Digests.Wait(context.Background()) // the builds behind the answer are not part of it
				b.StartTimer()
			}
		})
		b.Run("list-cached/"+mode.name, func(b *testing.B) {
			d := deps()
			h := Handler(d)
			for strings.Contains(get(h, list), `"pending":true`) {
				time.Sleep(20 * time.Millisecond)
			}
			// of the 50 newest sessions five read .env and five have a key in a result
			want := 0
			if mode.rules != nil {
				want = 10
			}
			if got := strings.Count(get(h, list), `"1 secret touched"`); got != want {
				b.Fatalf("%d rows name a secret, want %d", got, want)
			}
			b.ResetTimer()
			for range b.N {
				get(h, list)
			}
		})
		b.Run("first-view/"+mode.name, func(b *testing.B) {
			for i := range b.N {
				get(Handler(deps()), "/api/sessions/"+sessionID(rows[i%len(rows)])+"/view")
			}
		})
		b.Run("facts/"+mode.name, func(b *testing.B) {
			d := deps()
			for i := range b.N {
				if _, err := computeMemo(r.WithContext(b.Context()), d.viewSettings(), rows[i%len(rows)]); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
