package anthropic

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/cost"
)

// TestCostBook_TableParsesWithEveryModelSeen holds the embedded table to parse and to
// price every model the real store held when it was written (research Notes).
func TestCostBook_TableParsesWithEveryModelSeen(t *testing.T) {
	b := Adapter{}.CostBook()
	at := time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC)
	for _, m := range []string{"claude-opus-5-5", "claude-fable-5-2", "claude-sonnet-5-5", "claude-haiku-5-5"} {
		if _, ok := b.Table.Find(m, at, 0); !ok {
			t.Errorf("no price for %s", m)
		}
	}
	p, _ := b.Table.Find("claude-opus-5-5", at, 600_000)
	want := cost.Prices{Input: 4_000_000, Output: 20_000_000, CacheRead: 200_000, CacheWrite5m: 5_000_000, CacheWrite1h: 8_000_000}
	if p != want {
		t.Errorf("opus 5.5 at 600k prompt = %+v, want %+v (no long-context tier)", p, want)
	}
	if p, _ := b.Table.Find("claude-haiku-5-5", at, 100_001); p.Output != 2_500_000 {
		t.Errorf("haiku 5.5 over 100k: output %d, want 2.50/MTok", p.Output)
	}
}

// TestCostBook_Sonnet5 holds claude-sonnet-5, the model of Claude Code's auto-mode
// classifier calls, to its published prices from its release day, unpriced before it
// (spec 056 AC8, E9), and an exact cost for a call.
func TestCostBook_Sonnet5(t *testing.T) {
	b := Adapter{}.CostBook()
	from := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	p, ok := b.Table.Find("claude-sonnet-5", from, 0)
	want := cost.Prices{Input: 2_000_000, Output: 10_000_000, CacheRead: 200_000, CacheWrite5m: 2_500_000, CacheWrite1h: 4_000_000}
	if !ok || p != want {
		t.Fatalf("claude-sonnet-5 on 2026-06-30 = %+v (found %v), want %+v", p, ok, want)
	}
	if _, ok := b.Table.Find("claude-sonnet-5", from.Add(-time.Nanosecond), 0); ok {
		t.Error("claude-sonnet-5 priced before its release day")
	}
	cost.Register(Name, b)
	n := func(v int64) *int64 { return &v }
	// 5,000 input and 9 output: $0.01 + $0.00009.
	c := cost.Price(cost.Usage{Protocol: Name, Model: "claude-sonnet-5", At: time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC),
		Input: n(5000), Output: n(9), CacheWrite: n(0), CacheRead: n(0)})
	if c.Status != cost.StatusPriced || c.Estimated || cost.USD(c.Amount) != "0.01009" {
		t.Fatalf("cost = %+v (%s), want priced exact 0.01009", c, cost.USD(c.Amount))
	}
}

// TestCostBook_Opus56AndSonnet56 holds both models to their published prices from their
// release day, with no long-context tier and no price before it, and prices a call of each.
func TestCostBook_Opus56AndSonnet56(t *testing.T) {
	b := Adapter{}.CostBook()
	cost.Register(Name, b)
	from := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	n := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		model string
		want  cost.Prices
		usd   string // 1,000 input, 100 output and 10,000 cache read tokens
	}{
		{"claude-opus-5-6", cost.Prices{Input: 4_000_000, Output: 20_000_000, CacheRead: 200_000, CacheWrite5m: 5_000_000, CacheWrite1h: 8_000_000}, "0.008"},
		{"claude-sonnet-5-6", cost.Prices{Input: 2_000_000, Output: 10_000_000, CacheRead: 100_000, CacheWrite5m: 2_500_000, CacheWrite1h: 4_000_000}, "0.004"},
	} {
		for _, prompt := range []int64{0, 600_000} {
			if p, ok := b.Table.Find(tc.model, from, prompt); !ok || p != tc.want {
				t.Errorf("%s on 2026-12-21 at %d prompt = %+v (found %v), want %+v", tc.model, prompt, p, ok, tc.want)
			}
		}
		if _, ok := b.Table.Find(tc.model, from.Add(-time.Nanosecond), 0); ok {
			t.Errorf("%s priced before its release day", tc.model)
		}
		c := cost.Price(cost.Usage{Protocol: Name, Model: tc.model, At: from.Add(9 * time.Hour),
			Input: n(1000), Output: n(100), CacheWrite: n(0), CacheRead: n(10_000)})
		if c.Status != cost.StatusPriced || c.Estimated || cost.USD(c.Amount) != tc.usd {
			t.Errorf("%s: cost = %+v (%s), want priced exact %s", tc.model, c, cost.USD(c.Amount), tc.usd)
		}
	}
}

// TestCostBook_RealUsageDetail prices a redacted copy of a real usage event (2 input,
// 317 output, 199 1h writes, 226,054 reads) from the store.
func TestCostBook_RealUsageDetail(t *testing.T) {
	detail := `{"cache_creation":{"ephemeral_1h_input_tokens":199,"ephemeral_5m_input_tokens":0},"inference_geo":"global",` +
		`"iterations":[{"type":"message"}],"output_tokens_details":{"thinking_tokens":124},"service_tier":"standard","speed":"standard"}`
	cost.Register(Name, Adapter{}.CostBook())
	n := func(v int64) *int64 { return &v }
	c := cost.Price(cost.Usage{Protocol: Name, Model: "claude-opus-5-5", At: time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC),
		Input: n(2), Output: n(317), CacheWrite: n(199), CacheRead: n(226_054), Detail: json.RawMessage(detail)})
	if c.Status != cost.StatusPriced || c.Estimated || cost.USD(c.Amount) != "0.0531508" {
		t.Fatalf("cost = %+v (%s), want priced exact 0.0531508", c, cost.USD(c.Amount))
	}
}

func TestCostFacts(t *testing.T) {
	for _, tc := range []struct {
		detail  string
		split   *cost.Split
		variant string
	}{
		{`{"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":4}}`, &cost.Split{FiveMin: 3, OneHour: 4}, ""},
		{`{"cache_creation":{"ephemeral_5m_input_tokens":3}}`, nil, ""},
		{`{}`, nil, ""},
		{`not json`, nil, ""},
		{`{"speed":"fast"}`, nil, "fast"},
		{`{"speed":"standard","inference_geo":"us"}`, nil, "us"},
		{`{"speed":"standard","inference_geo":"global"}`, nil, ""},
	} {
		f := costFacts(json.RawMessage(tc.detail))
		if (f.Split == nil) != (tc.split == nil) || (f.Split != nil && *f.Split != *tc.split) || f.Variant != tc.variant {
			t.Errorf("%s: facts = %+v, want split %v variant %q", tc.detail, f, tc.split, tc.variant)
		}
	}
}
