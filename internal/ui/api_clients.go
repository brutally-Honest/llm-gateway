package ui

import (
	"cmp"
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

// clientWords is one client as the page words it (GET /api/clients).
type clientWords struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
}

// mountClients mounts the words for the clients. They are fixed while the gateway runs, so no
// store is read.
func mountClients(api chi.Router, d Deps) {
	items := []clientWords{}
	for id, rules := range d.Rules {
		if n, ok := rules.(ClientNamer); ok {
			items = append(items, clientWords{ID: id, Name: n.DisplayName(), Command: n.StartCommand()})
		}
	}
	slices.SortFunc(items, func(a, b clientWords) int { return cmp.Compare(a.ID, b.ID) })
	api.Get("/clients", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, struct {
			Items []clientWords `json:"items"`
		}{items})
	})
}
