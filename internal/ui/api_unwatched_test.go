package ui

import (
	"slices"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Spec 052 AC21: a session's view names the folders the file sensor marked too big to
// watch, from the running sensor at request time; the cached view stays clean, so another
// session or a later request without the mark never shows it.
func TestView_NamesFoldersTooBigToWatch(t *testing.T) {
	e, d := viewEnv(t)
	d.callWith("a", 1, false, nil, "user:fix the retry")
	who := sessIdent{core.PrincipalLocal, "cc", "k"}
	marked := e.d
	marked.Unwatched = func(id store.SessionIdent) []string {
		if id.Key == "k" {
			return []string{"/work/huge"}
		}
		return nil
	}
	v, err := marked.cachedView(t.Context(), who, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(v.Files.Unwatched, []string{"/work/huge"}) {
		t.Fatalf("Files.Unwatched = %v, want [/work/huge]", v.Files.Unwatched)
	}
	plain, err := e.d.cachedView(t.Context(), who, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Files.Unwatched) != 0 {
		t.Fatalf("the cached view kept the mark: %v", plain.Files.Unwatched)
	}
}
