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

// The export formats.
const (
	FormatMarkdown = "markdown"
	FormatJSON     = "json"
)

// JSONFormat and JSONVersion identify the JSON document (docs/reference.md, "JSON format, version 1").
// The version changes when a field is removed or changes meaning; adding a field does not.
const (
	JSONFormat  = "llm-gateway.session-export"
	JSONVersion = 1
)

// JSONWarning is the warning the JSON document carries: Warning without Markdown.
const JSONWarning = "This file holds prompts, replies and tool output as sent, " +
	"secrets included. Nothing is redacted (ADR 0005). Share it only with people who may see them."

// Options are what an export includes. The zero value is Markdown without diffs.
type Options struct {
	Format string // FormatMarkdown (default) or FormatJSON
	Diffs  bool   // include the full diff of every file change
}

// ParseFormat returns the canonical format for s: "" is Markdown; anything but "markdown"
// and "json" is an error.
func ParseFormat(s string) (string, error) {
	switch s {
	case "", FormatMarkdown:
		return FormatMarkdown, nil
	case FormatJSON:
		return FormatJSON, nil
	}
	return "", fmt.Errorf("unknown format %q: want markdown or json", s)
}

// ContentType is the Content-Type header value for a canonical format.
func ContentType(format string) string {
	if format == FormatJSON {
		return "application/json; charset=utf-8"
	}
	return "text/markdown; charset=utf-8"
}

// Diff statuses: why an entry holds a diff or does not.
const (
	StatusOK         = "ok"
	StatusNoBefore   = "no_before"  // a modified file with no earlier copy stored
	StatusNoCopy     = "no_copy"    // no copy after the change: binary or over max_copy_bytes at capture
	StatusUnreadable = "unreadable" // a stored copy could not be read
	StatusBinary     = "binary"     // a copy holds a NUL byte or invalid UTF-8
	StatusTooBig     = "too_big"    // a copy is over the export's per-copy limit
	StatusLimit      = "limit"      // the export's total diff limit was already used up
)

// DiffEntry is one file change's diff, or the reason it has none.
type DiffEntry struct {
	EffectID  int64  `json:"effect_id"`
	Path      string `json:"path"`
	Change    string `json:"change"`
	At        string `json:"at"`
	Status    string `json:"status"`
	Note      string `json:"note"`
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated"`
}

// DiffSet is every file change of a session with its diff or the reason it has none.
type DiffSet struct {
	Items      []DiffEntry `json:"items"`
	LimitBytes int         `json:"limit_bytes"`
	LimitHit   bool        `json:"limit_hit"`
}

// Render is the export file for v in format: Markdown (anything but "json") or JSON.
// diffs is nil when the export holds no diffs; then the Markdown is exactly MarkdownWith.
func Render(v timeline.View, id string, incomplete bool, diffs *DiffSet, format string) []byte {
	if format == FormatJSON {
		return renderJSON(v, id, incomplete, diffs)
	}
	var b strings.Builder
	b.WriteString(MarkdownWith(v, incomplete))
	if diffs != nil {
		diffSection(&b, *diffs)
	}
	return []byte(b.String())
}

// jsonDoc is the JSON export. Session is the view exactly as /api/sessions/{id}/view
// serves it, except that the request-time Files.Unwatched list (set by the handler from the
// file sensor) is not filled: it describes the live gateway, not the stored session.
type jsonDoc struct {
	Format     string        `json:"format"`
	Version    int           `json:"version"`
	Warning    string        `json:"warning"`
	Incomplete bool          `json:"incomplete"`
	SessionID  string        `json:"session_id"`
	Session    timeline.View `json:"session"`
	Diffs      *DiffSet      `json:"diffs"`
}

func renderJSON(v timeline.View, id string, incomplete bool, diffs *DiffSet) []byte {
	if diffs != nil && diffs.Items == nil {
		d := *diffs
		d.Items = []DiffEntry{}
		diffs = &d
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	// Encoding plain structs of strings and numbers cannot fail.
	_ = enc.Encode(jsonDoc{JSONFormat, JSONVersion, JSONWarning, incomplete, id, v, diffs})
	return buf.Bytes()
}

// diffSection appends the "File diffs" section. Every path, change and note is captured or
// derived text, so it goes through code() and esc(); a diff goes in a fence that is longer
// than any backtick run inside it, so it cannot end the fence.
func diffSection(b *strings.Builder, d DiffSet) {
	b.WriteString("## File diffs\n\n")
	if len(d.Items) == 0 {
		b.WriteString("No file changes.\n")
		return
	}
	notShown := 0
	for _, it := range d.Items {
		head := "### " + code(it.Path)
		if meta := join(esc(it.Change), esc(it.At)); meta != "" {
			head += " (" + meta + ")"
		}
		b.WriteString(head + "\n\n")
		if it.Status != StatusOK {
			if it.Status == StatusLimit {
				notShown++
			}
			note := it.Note
			if note == "" {
				note = "no diff: " + it.Status
			}
			b.WriteString(esc(note) + "\n\n")
			continue
		}
		text := strings.ReplaceAll(it.Diff, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		if text == "" {
			b.WriteString("No differences.\n\n")
			continue
		}
		fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))
		b.WriteString(fence + "diff\n" + strings.TrimRight(text, "\n") + "\n" + fence + "\n\n")
		if it.Truncated {
			b.WriteString("(diff truncated at the line limit)\n\n")
		}
	}
	if d.LimitHit {
		fmt.Fprintf(b, "The export's diff limit of %s was hit: %d file changes are listed without their diff.\n",
			byteSize(d.LimitBytes), notShown)
	}
}

func longestRun(s string, c rune) int {
	longest, run := 0, 0
	for _, r := range s {
		if r == c {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

func byteSize(n int) string {
	if n > 0 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

// FileName is the download name of an export: ASCII letters, digits, "_" and "-" only,
// never a leading dot, at most 100 bytes. client and key come from the session id and may
// hold anything; the hash of the whole id keeps two sessions apart.
func FileName(client, key, id, format string) string {
	sum := sha256.Sum256([]byte(id))
	hash := hex.EncodeToString(sum[:])[:8]
	ext := ".md"
	if format == FormatJSON {
		ext = ".json"
	}
	// 8 + 16 + 1 + 60 + 1 + 8 + 5 = 99 bytes at most.
	stem := cut(slug(client), 16)
	if k := cut(slug(key), 60); k != "" {
		if stem != "" {
			stem += "-"
		}
		stem += k
	}
	if stem == "" {
		return "session-" + hash + ext
	}
	return "session-" + stem + "-" + hash + ext
}

// slug maps every run of characters outside [A-Za-z0-9_-] to one "-" and trims "-".
func slug(s string) string {
	var b strings.Builder
	dash := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			b.WriteByte(c)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// cut is s cut to n bytes, with any trailing "-" trimmed. s is ASCII here.
func cut(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.Trim(s, "-")
}
