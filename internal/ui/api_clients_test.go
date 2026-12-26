package ui

import (
	"net/http"
	"strings"
	"testing"
)

// namedRules is a client that says its name and how to start it.
type namedRules struct{ testRules }

func (namedRules) DisplayName() string  { return "Client A" }
func (namedRules) StartCommand() string { return "client-a" }

// The page's words for a client come from its profile; one that does not name itself is left
// out, and with none the list is empty, never null.
func TestAPIClients_NamesTheClientsThatSayTheirName(t *testing.T) {
	for _, tt := range []struct {
		name  string
		rules map[string]ClientRules
		want  string
	}{
		{"none", nil, `{"items":[]}`},
		{"one does not say", map[string]ClientRules{"cc": testRules{}}, `{"items":[]}`},
		{"in order of the id", map[string]ClientRules{"z": testRules{}, "client-b": namedRules{}, "client-a": namedRules{}},
			`{"items":[{"id":"client-a","name":"Client A","command":"client-a"},{"id":"client-b","name":"Client A","command":"client-a"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, Handler(Deps{Addr: addr, Rules: tt.rules}), "GET", "/api/clients", nil)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tt.want {
				t.Errorf("status %d body %s, want 200 %s", rec.Code, rec.Body, tt.want)
			}
		})
	}
}
