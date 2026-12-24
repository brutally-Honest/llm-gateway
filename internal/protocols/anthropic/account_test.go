package anthropic_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/protocols/anthropic"
)

// orgID is a UUID-shaped id made at run time from a fixed seed, so the repo holds none.
func orgID(n int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "seed-64/%d", n))
	h := hex.EncodeToString(sum[:16])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func orgHeaders(id string) http.Header {
	h := http.Header{}
	h.Set("anthropic-organization-id", id)
	return h
}

// AC4: the label is "org " and six hex digits, the same for the same id, different for
// another, and neither the id nor a part of it.
func TestOrgLabel(t *testing.T) {
	shape := regexp.MustCompile(`^org [0-9a-f]{6}$`)
	a := anthropic.Adapter{}
	seen := map[string]string{}
	for n := range 50 {
		id := orgID(n)
		label := a.OrgLabel(orgHeaders(id))
		if !shape.MatchString(label) {
			t.Fatalf("OrgLabel = %q, want %v", label, shape)
		}
		if again := a.OrgLabel(orgHeaders(id)); again != label {
			t.Errorf("same id gave %q then %q", label, again)
		}
		if other, ok := seen[label]; ok {
			t.Errorf("ids %s and %s share %q", other, id, label)
		}
		seen[label] = id
		digits := strings.TrimPrefix(label, "org ")
		plain := strings.ReplaceAll(id, "-", "")
		if strings.HasPrefix(plain, digits) || strings.HasSuffix(plain, digits) ||
			strings.Contains(plain, digits) || strings.Contains(label, id) {
			t.Errorf("label %q holds part of the id %s", label, id)
		}
	}
}

// AC4: a response that names no organisation has no label.
func TestOrgLabel_NoHeader(t *testing.T) {
	for name, h := range map[string]http.Header{
		"nil":            nil,
		"empty":          {},
		"empty value":    orgHeaders(""),
		"workspace only": {"Anthropic-Workspace-Id": {orgID(1)}},
	} {
		if got := (anthropic.Adapter{}).OrgLabel(h); got != "" {
			t.Errorf("%s: OrgLabel = %q, want none", name, got)
		}
	}
}
