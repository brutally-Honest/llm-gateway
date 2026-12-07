package install

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// The one printer of the install, uninstall and doctor output (spec 052 #33, research
// D19). It owns the markers, the column widths, the headings and the wrapping at 80
// columns, so no section lays out its own.
const (
	// lineWidth is the widest a line gets, counted in runes. Only a line holding one
	// unbroken path may pass it (spec E18).
	lineWidth = 80

	markOK   = "✓" // done, found, will be done
	markOff  = "–" // optional, skipped, kept
	markTodo = "!" // needs action
	markFail = "✗" // failed

	// A row is "  M name  state  detail": the marker, the name column and the state
	// column have one width in every section.
	nameWidth  = 16
	stateWidth = 9
)

// detailCol is where a row's detail, and every line that continues it, starts.
const detailCol = 2 + 1 + 1 + nameWidth + 2 + stateWidth + 2

// pad is s padded with spaces to width runes; a longer s is left whole.
func pad(s string, width int) string {
	if n := utf8.RuneCountInString(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}

// glue stands in for a space inside a unit that must not be broken.
const glue = "\ue000"

// unbreakable makes s one word for wrapText: a command or a path with spaces.
func unbreakable(s string) string { return strings.ReplaceAll(s, " ", glue) }

// units are the parts of a text that are commands: a `quoted` span, what follows "run: "
// or "log: ", and the gateway's, make's and rm's own commands. wrapText keeps each whole.
var units = regexp.MustCompile("`[^`]*`|\\b(?:run|log): [^;\\n]+|\\bgateway (?:install|uninstall|doctor)(?: --?[a-z-]+)*|\\bmake [a-z-]+|\\brm [^ \\n]+")

// protect glues each unit together. A "run: " or "log: " unit ends at a semicolon, the end
// of the line, or where a sentence goes on (". ", ", " or " (").
func protect(text string) string {
	return units.ReplaceAllStringFunc(text, func(m string) string {
		if k := strings.Index(m, ": "); k > 0 && m[0] != '`' {
			cmd, rest := m[k+2:], ""
			for _, stop := range []string{". ", ", ", " ("} {
				if i := strings.Index(cmd, stop); i >= 0 {
					cmd, rest = cmd[:i], cmd[i:]
				}
			}
			return m[:k+2] + unbreakable(cmd) + protect(rest)
		}
		return unbreakable(m)
	})
}

// wrapText breaks text into lines of at most width runes, at spaces only. A word wider
// than the line, such as a path or a command (see units), is never broken: it takes a
// line of its own. Newlines in text start a new line.
func wrapText(text string, width int) []string {
	var out []string
	for para := range strings.SplitSeq(protect(text), "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			switch {
			case line == "":
				line = w
			case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(w) <= width:
				line += " " + w
			default:
				out = append(out, line)
				line = w
			}
		}
		out = append(out, line)
	}
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], glue, " ")
	}
	return out
}

// Escape codes of the style layer (spec 053 F). They are written only when Env.Style is
// set, and never count toward the width.
const (
	codeBold   = "1"
	codeDim    = "2"
	codeRed    = "31"
	codeGreen  = "32"
	codeYellow = "33"
)

// paint wraps s in an escape code when the style is on.
func (e *Env) paint(code, s string) string {
	if !e.Style || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (e *Env) dim(s string) string  { return e.paint(codeDim, s) }
func (e *Env) bold(s string) string { return e.paint(codeBold, s) }

// mark is a marker in its colour: ✓ green, – yellow, ! and ✗ red.
func (e *Env) mark(m string) string {
	switch m {
	case markOK:
		return e.paint(codeGreen, m)
	case markOff:
		return e.paint(codeYellow, m)
	case markTodo, markFail:
		return e.paint(codeRed, m)
	}
	return m
}

// hang prints lead, then text wrapped to fit the line; lines after the first start under
// the text, at the width of lead.
func (e *Env) hang(lead, text string) { e.hangWith(lead, text, nil) }

// hangWith is hang with each wrapped line of text passed through style (nil: as it is),
// for the explanations that print dim.
func (e *Env) hangWith(lead, text string, style func(string) string) {
	indent := visibleLen(lead)
	for i, l := range wrapText(text, max(lineWidth-indent, 1)) {
		if style != nil && l != "" {
			l = style(l)
		}
		switch {
		case i == 0:
			l = lead + l
		case l != "":
			l = strings.Repeat(" ", indent) + l
		}
		e.raw(strings.TrimRight(l, " "))
	}
}

// raw prints one line as it is, and notes it when it passes the width: only a line that
// cannot be broken gets here that wide. Escape codes are not counted.
func (e *Env) raw(line string) {
	if visibleLen(line) > lineWidth {
		if e.verbatim == nil {
			e.verbatim = map[string]bool{}
		}
		e.verbatim[stripEscapes(line)] = true
	}
	e.printf("%s\n", line)
}

// heading starts a section.
func (e *Env) heading(title string) { e.printf("%s\n", e.bold(title)) }

// kv is a fact with no marker: a name, then its value, wrapped under itself.
func (e *Env) kv(name, value string) {
	e.hang("    "+pad(name, nameWidth)+"  ", value)
}

// row is one line of a section's table: a marker (or "" for none), a name, a state and a
// detail, which wraps under itself.
func (e *Env) row(mark, name, state, detail string) {
	if mark == "" {
		mark = " "
	}
	e.hang("  "+e.mark(mark)+" "+pad(name, nameWidth)+"  "+pad(state, stateWidth)+"  ", detail)
}

// more continues the detail of the row above.
func (e *Env) more(text string) { e.hangWith(strings.Repeat(" ", detailCol), text, e.dim) }

// item is a marked line outside a table: the marker, then text wrapped under itself.
func (e *Env) item(indent int, mark, text string) {
	e.hang(strings.Repeat(" ", indent)+e.mark(mark)+" ", text)
}

// aside is item with the text dim: a note or an off feature, an explanation.
func (e *Env) aside(indent int, mark, text string) {
	e.hangWith(strings.Repeat(" ", indent)+e.mark(mark)+" ", text, e.dim)
}

// indented prints text whose lines may start with spaces: a line indented by 1 to 3 is
// wrapped under its own first word; one indented by 4 or more is a snippet and is kept
// as it is.
func (e *Env) indented(text string) { e.indentedBy("", text) }

func (e *Env) indentedBy(base, text string) {
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		lead := line[:len(line)-len(strings.TrimLeft(line, " "))]
		if len(lead) >= 4 {
			e.raw(base + line)
			continue
		}
		e.hang(base+lead, line)
	}
}

// para is plain text under a heading; see indented.
func (e *Env) para(text string) { e.indentedBy("  ", text) }

// command prints a shell command a user copies, on one line: breaking it would change
// what runs. A command wider than the line may pass 80, as a long path may (E18).
func (e *Env) command(prefix, cmd string) { e.raw(prefix + cmd) }

// code prints lines of a file or a command exactly as they are. They are not wrapped:
// breaking one would change what the user copies.
func (e *Env) code(prefix, lines string) {
	for line := range strings.SplitSeq(strings.TrimSuffix(lines, "\n"), "\n") {
		if line == "" {
			e.printf("\n")
			continue
		}
		e.raw(prefix + line)
	}
}

// escapes matches the colour and bold codes the printer writes.
var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// stripEscapes is s without escape codes: what a reader sees.
func stripEscapes(s string) string { return escapes.ReplaceAllString(s, "") }

// visibleLen is the width of s in runes, escape codes not counted.
func visibleLen(s string) int { return utf8.RuneCountInString(stripEscapes(s)) }

// box prints rows in a thin box. The title, when there is one, sits in the top border. The
// width is that of the widest row, escape codes not counted. Copy lines never go in one.
func (e *Env) box(title string, rows []string) {
	inner := 2
	if title != "" {
		inner = utf8.RuneCountInString(title) + 4
	}
	for _, r := range rows {
		inner = max(inner, visibleLen(r)+2)
	}
	top := strings.Repeat("─", inner)
	if title != "" {
		top = "─ " + title + " " + strings.Repeat("─", inner-utf8.RuneCountInString(title)-3)
	}
	e.printf("┌%s┐\n", top)
	for _, r := range rows {
		e.printf("│ %s%s │\n", r, strings.Repeat(" ", inner-2-visibleLen(r)))
	}
	e.printf("└%s┘\n", strings.Repeat("─", inner))
}

// banner opens install: a line and a blank one, or the line in a box when styled.
func (e *Env) banner() {
	text := "llm-gateway installer · " + shownVersion(e.Version)
	if e.Style {
		e.box("", []string{text})
	} else {
		e.printf("%s\n", text)
	}
	e.printf("\n")
}
