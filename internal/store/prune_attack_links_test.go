package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// toolTurn is the events of one call whose history holds an assistant tool call and the
// user's tool result, with the tool result's raw value given.
func toolTurn(resultRaw string) []core.Event {
	in := json.RawMessage(`{"command":"ls"}`)
	out := json.RawMessage(`{"type":"text","text":"a.txt"}`)
	return []core.Event{
		{Kind: core.KindRequest, Request: &core.RequestEvent{Model: "m"}},
		{Kind: core.KindMessage, Message: &core.MessageEvent{Index: 0, Role: "assistant", Source: core.SourceRequestHistory,
			Blocks: []core.Block{{Type: core.BlockToolCall, ToolCallID: "toolu_same"}}}},
		{Kind: core.KindToolCall, ToolCall: &core.ToolCallEvent{ID: "toolu_same", Name: "Bash", Input: in,
			ExecutedBy: core.ExecutedByClient, Source: core.SourceRequestHistory,
			Raw: json.RawMessage(`{"type":"tool_use","id":"toolu_same","name":"Bash","input":{"command":"ls"}}`)}},
		{Kind: core.KindMessage, Message: &core.MessageEvent{Index: 1, Role: "user", Source: core.SourceRequestHistory,
			Blocks: []core.Block{{Type: core.BlockToolResult, ToolCallID: "toolu_same"}}}},
		{Kind: core.KindToolResult, ToolResult: &core.ToolResultEvent{ToolCallID: "toolu_same", Content: out,
			ExecutedBy: core.ExecutedByClient, Source: core.SourceRequestHistory, Raw: json.RawMessage(resultRaw)}},
	}
}

// A known limit (research.md D31): a tool block's hash is fixed by its id and value, but the
// raw value its link also points at is not (Claude Code moves cache_control from block to
// block between calls). Two sessions with the same block and different raw values share
// the block, so the link block → raw of the deleted session keeps that raw value while the
// kept session lives. It is bounded: once that session goes too, so does the raw value.
func TestPrune_SharedToolBlockRawGoesWithTheLastSession(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	w := &refsWorld{t: t, s: s, needed: map[string][]string{}}
	oldRaw := `{"type":"tool_result","tool_use_id":"toolu_same","content":{"type":"text","text":"a.txt"},"cache_control":{"type":"ephemeral"}}`
	newRaw := `{"type":"tool_result","tool_use_id":"toolu_same","content":{"type":"text","text":"a.txt"}}`
	w.save("old", daysAgo(40), toolTurn(oldRaw))
	w.save("new", daysAgo(20), toolTurn(newRaw))
	prune(t, s, 30)
	db := rawDB(t, dir)
	_, contents, err := core.Canonicalize(toolTurn(oldRaw), nil)
	if err != nil {
		t.Fatal(err)
	}
	var rawHash string
	for _, c := range contents {
		if strings.Contains(string(c.Bytes), "cache_control") {
			rawHash = c.Hash
		}
	}
	if rawHash == "" {
		t.Fatal("old raw not among the contents")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE hash = ?`, rawHash); n != 1 {
		t.Errorf("the old raw value: %d rows while the session sharing its block is kept; the known limit is 1", n)
	}
	// Once the session sharing the block is old too, everything goes.
	prune(t, s, 10)
	if n := count(t, db, `SELECT COUNT(*) FROM content`); n != 0 {
		t.Errorf("%d content rows left after both sessions went", n)
	}
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
}
