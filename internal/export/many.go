package export

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// MaxSessions is the most sessions one export holds (spec 060 AC21). Each session is built
// in full and held in memory until the file is written, so the bound is on memory and on
// how long one request runs.
const MaxSessions = 20

// JSONManyFormat names the several-session JSON document; it shares JSONVersion's rule.
const JSONManyFormat = "llm-gateway.sessions-export"

// JSONManyVersion is the several-session document's version.
const JSONManyVersion = 1

// Item is one session of a several-session export: its id, view, whether some of its stored
// content could not be read, and its diffs (nil when the export holds none).
type Item struct {
	ID         string
	View       timeline.View
	Incomplete bool
	Diffs      *DiffSet
}

// RenderMany is the export file for several sessions, in the order given. Markdown carries
// the warning once, then each session as its own export would after the warning, separated
// by a rule; JSON is JSONManyFormat. The diffs of every session come from one shared budget,
// so a session's LimitHit says the budget ran out at or before it.
func RenderMany(items []Item, format string) []byte {
	incomplete := false
	for _, it := range items {
		incomplete = incomplete || it.Incomplete
	}
	if format == FormatJSON {
		return renderManyJSON(items, incomplete)
	}
	var b strings.Builder
	b.WriteString(Warning + "\n\n")
	if incomplete {
		b.WriteString(IncompleteNote + "\n\n")
	}
	fmt.Fprintf(&b, "This file holds %d sessions, in the order they were chosen.\n\n", len(items))
	for i, it := range items {
		fmt.Fprintf(&b, "---\n\nSession %d of %d: %s\n\n", i+1, len(items), code(it.ID))
		session(&b, it.View, it.Incomplete)
		if it.Diffs != nil {
			diffSection(&b, *it.Diffs)
			b.WriteString("\n")
		}
	}
	return []byte(b.String())
}

// manyItemJSON is one session in the several-session JSON document: the single export's
// fields without the per-file format, version and warning.
type manyItemJSON struct {
	SessionID  string        `json:"session_id"`
	Incomplete bool          `json:"incomplete"`
	Session    timeline.View `json:"session"`
	Diffs      *DiffSet      `json:"diffs"`
}

type manyDoc struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	Warning    string         `json:"warning"`
	Incomplete bool           `json:"incomplete"`
	Sessions   []manyItemJSON `json:"sessions"`
}

func renderManyJSON(items []Item, incomplete bool) []byte {
	doc := manyDoc{JSONManyFormat, JSONManyVersion, JSONWarning, incomplete, make([]manyItemJSON, 0, len(items))}
	for _, it := range items {
		d := it.Diffs
		if d != nil && d.Items == nil {
			c := *d
			c.Items = []DiffEntry{}
			d = &c
		}
		doc.Sessions = append(doc.Sessions, manyItemJSON{it.ID, it.Incomplete, it.View, d})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	// Encoding plain structs of strings and numbers cannot fail.
	_ = enc.Encode(doc)
	return buf.Bytes()
}

// ManyFileName is the download name of a several-session export:
// sessions-<count>-<first 8 hex of sha256 of the ids joined by newlines>, so it holds only
// safe characters whatever the ids hold.
func ManyFileName(ids []string, format string) string {
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	ext := ".md"
	if format == FormatJSON {
		ext = ".json"
	}
	return fmt.Sprintf("sessions-%d-%s%s", len(ids), hex.EncodeToString(sum[:])[:8], ext)
}
