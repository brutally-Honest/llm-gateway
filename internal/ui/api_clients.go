package ui

import (
	"cmp"
	"maps"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
)

// ClientNamer is an optional interface of a client's rules: what people call the client and
// what they type to start it. The page names no client by itself; without one it says "your
// coding agent".
type ClientNamer interface {
	// DisplayName is the client's name as people write it.
	DisplayName() string
	// StartCommand is what starts it in a terminal, "" when nothing does.
	StartCommand() string
}

// ToolLabeler is an optional interface of a client's rules: the tools that a table of tools calls
// by another word than the client's own name for them. The data keeps the client's name.
type ToolLabeler interface {
	ToolLabels() map[string]string
}

// clientWords is one client as the page words it (GET /api/clients).
type clientWords struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Command    string            `json:"command"`
	ToolLabels map[string]string `json:"tool_labels"`
}

// ToolLabel is what a table of tools calls the tool: the word of the first client, by id, that has
// one for it, else its name.
func (d Deps) ToolLabel(name string) string {
	for _, id := range slices.Sorted(maps.Keys(d.Rules)) {
		if l, ok := d.Rules[id].(ToolLabeler); ok && l.ToolLabels()[name] != "" {
			return l.ToolLabels()[name]
		}
	}
	return name
}

// mountClients mounts the words for the clients. They are fixed while the gateway runs, so no
// store is read.
func mountClients(api chi.Router, d Deps) {
	items := []clientWords{}
	for id, rules := range d.Rules {
		if n, ok := rules.(ClientNamer); ok {
			c := clientWords{ID: id, Name: n.DisplayName(), Command: n.StartCommand(), ToolLabels: map[string]string{}}
			if l, ok := rules.(ToolLabeler); ok {
				c.ToolLabels = l.ToolLabels()
			}
			items = append(items, c)
		}
	}
	slices.SortFunc(items, func(a, b clientWords) int { return cmp.Compare(a.ID, b.ID) })
	api.Get("/clients", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, struct {
			Items []clientWords `json:"items"`
		}{items})
	})
}
