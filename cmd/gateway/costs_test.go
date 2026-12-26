package main

import (
	"strings"
	"testing"
	"time"
)

// 070 AC17: `gateway costs` says what the API says; a model with no price reads unknown.
func TestCosts_CommandMatchesAPI(t *testing.T) {
	dir := statsStore(t)
	since := time.Date(2026, 4, 11, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	code, doc, errs := runRead(t, runCosts, dir, "costs", "--since", since, "--json")
	if code != exitOK || !strings.Contains(doc, `"model":"made-up-model"`) {
		t.Fatalf("costs = %d %s %s", code, doc, errs)
	}
	sameAsAPI(t, dir, "llm-gateway.costs", doc, "/api/costs?since="+since)
	code, text, _ := runRead(t, runCosts, dir, "costs")
	if code != exitOK || !strings.Contains(text, "made-up-model") || !strings.Contains(text, "All models") ||
		!strings.Contains(text, "No price, not in the amounts: made-up-model") ||
		!strings.Contains(text, "captured without an agent id count as main agent") {
		t.Errorf("text = %d %s", code, text)
	}
	if code, doc, _ := runRead(t, runCosts, dir, "costs", "extra", "--json"); code != exitConfig || !strings.Contains(doc, `"code":"usage"`) {
		t.Errorf("argument = %d %s", code, doc)
	}
}
