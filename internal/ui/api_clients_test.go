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

// labelledRules also has a word of its own for a tool.
type labelledRules struct{ namedRules }

func (labelledRules) ToolLabels() map[string]string { return map[string]string{"spawn": "Subagent"} }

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
		{"in order of the id", map[string]ClientRules{"z": testRules{}, "client-b": labelledRules{}, "client-a": namedRules{}},
			`{"items":[{"id":"client-a","name":"Client A","command":"client-a","tool_labels":{}},` +
				`{"id":"client-b","name":"Client A","command":"client-a","tool_labels":{"spawn":"Subagent"}}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, Handler(Deps{Addr: addr, Rules: tt.rules}), "GET", "/api/clients", nil)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tt.want {
				t.Errorf("status %d body %s, want 200 %s", rec.Code, rec.Body, tt.want)
			}
		})
	}
}

// A tool's label is the word of a client that has one; any other tool keeps its name.
func TestToolLabel(t *testing.T) {
	d := Deps{Rules: map[string]ClientRules{"a": testRules{}, "b": labelledRules{}}}
	for name, want := range map[string]string{"spawn": "Subagent", "Bash": "Bash", "": ""} {
		if got := d.ToolLabel(name); got != want {
			t.Errorf("ToolLabel(%q) = %q, want %q", name, got, want)
		}
	}
	if got := (Deps{}).ToolLabel("spawn"); got != "spawn" {
		t.Errorf("with no client: %q, want the name", got)
	}
}
