package timeline

import (
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Spec 076 AC15: a session whose file is not understood any more shows no total, also when calls
// were read before.
func TestBuildView_UnknownFormatHasNoTotals(t *testing.T) {
	in := ViewInput{Source: store.SessionSource{Source: "app", ReadState: store.ReadUnknown}}
	v := BuildView(in)
	k := v.Overview.Tokens
	if k.Input != nil || k.Output != nil || k.CacheRead != nil || k.CacheWrite != nil || !k.Incomplete || k.Cost.Priced != 0 || !k.Cost.Partial {
		t.Errorf("tokens = %+v", k)
	}
	if v.Overview.Source != "app" {
		t.Errorf("source = %q", v.Overview.Source)
	}
}
