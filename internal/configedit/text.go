// Package configedit changes one key of the gateway's config file and nothing else: the text
// edit, the checks that only that key differs, and the one-step write (spec 075, spec 052 D4).
// install uses it for capture.dir, the gateway and `gateway keep-days` for capture.keep_days.
package configedit

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	topCapture = regexp.MustCompile(`^capture[ ]*:[ ]*(#.*)?$`)
	anyCapture = regexp.MustCompile(`^["']?capture["']?[ ]*:`)
	anchorish  = regexp.MustCompile(`(^|[\s:\[{,-])[&*][A-Za-z0-9_]|<<[ ]*:|(^|\s)![^\s]`)

	// keepKey is the key's own line, whatever its value.
	keepKey = regexp.MustCompile(`^["']?keep_days["']?[ ]*:`)
	// keepLine is that line in the one form that is edited: a plain number or nothing, and
	// a comment.
	keepLine = regexp.MustCompile(`^(["']?keep_days["']?[ ]*:)([ ]*)("\+?[0-9]*"|'\+?[0-9]*'|\+?[0-9]*|~|null)((?:[ ]+#.*|[ ]*))$`)
	// keepOff is the key as a comment: what install writes for "forever", and what "forever"
	// makes of the key's line (D2). Prose after the number makes it a person's own comment.
	keepOff = regexp.MustCompile(`^#[ ]*(keep_days[ ]*:)[ ]*[0-9]*((?:[ ]+#.*|[ ]*))$`)
)

// block is the top-level capture: mapping of a config, in lines without their endings.
type block struct {
	lines []string
	cr    bool // every line ends with \r\n
	at    int  // the capture: line, or -1
	end   int  // the first line after the block
	child string
}

// scan finds the capture block, or says why the file cannot be edited safely.
func scan(text string) (block, string) {
	b := block{at: -1}
	if strings.Contains(text, "\r") {
		if strings.Count(text, "\r") != strings.Count(text, "\r\n") || strings.Count(text, "\n") != strings.Count(text, "\r\n") {
			return b, "it mixes line endings"
		}
		b.cr = true
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	b.lines = strings.Split(text, "\n")
	for i, l := range b.lines {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if anchorish.MatchString(l) {
			return b, "it uses anchors, aliases or tags"
		}
		if strings.HasPrefix(l, "\t") || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "...") {
			return b, "it uses tabs or several documents"
		}
		if anyCapture.MatchString(l) {
			if b.at >= 0 {
				return b, "it names capture twice"
			}
			b.at = i
		}
	}
	if b.at < 0 {
		return b, ""
	}
	if !topCapture.MatchString(b.lines[b.at]) {
		return b, "its capture: is not a plain block mapping"
	}
	b.end = len(b.lines)
	for j := b.at + 1; j < len(b.lines); j++ {
		t := strings.TrimSpace(b.lines[j])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		ind := indentOf(b.lines[j])
		if ind == "" {
			b.end = j
			break
		}
		if b.child == "" {
			if strings.HasPrefix(t, "-") || strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
				return b, "its capture: is not a block mapping"
			}
			b.child = ind
		}
	}
	return b, ""
}

func indentOf(l string) string { return l[:len(l)-len(strings.TrimLeft(l, " "))] }

// text is the lines again, with the file's own line endings.
func (b block) text() string {
	out := strings.Join(b.lines, "\n")
	if b.cr {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return out
}

// insert puts line right under capture:.
func (b *block) insert(line string) {
	out := append([]string{}, b.lines[:b.at+1]...)
	out = append(out, line)
	b.lines = append(out, b.lines[b.at+1:]...)
}

// add appends a capture: block that holds line, with header as its comment. Every line
// that is there stays.
func (b *block) add(header, line string) {
	n := len(b.lines)
	blank := n == 1 && b.lines[0] == ""
	if blank {
		b.lines = nil
	} else {
		if b.lines[n-1] == "" { // the text ends with a line ending
			b.lines = b.lines[:n-1]
		}
		if m := len(b.lines); m > 0 && b.lines[m-1] != "" {
			b.lines = append(b.lines, "")
		}
	}
	b.lines = append(b.lines, header, "capture:", "  "+line, "")
}

// AddCaptureDir returns text with capture.dir set to dir, keeping every other line, or why
// it cannot do that safely. Block style only: a top-level capture: mapping gets dir as its
// first child; no capture: at all gets a block appended. The caller knows dir is not set.
func AddCaptureDir(text, dir string) (string, string) {
	if strings.Contains(text, "\r") {
		return "", "it has Windows line endings"
	}
	b, why := scan(text)
	switch {
	case why != "":
		return "", why
	case b.at < 0:
		b.add("# Where captures are stored, written by `gateway install` (docs/install.md).", CaptureDirLine(dir))
	case b.child == "":
		return "", "its capture: is empty"
	default:
		b.insert(b.child + CaptureDirLine(dir))
	}
	return b.text(), ""
}

// CaptureDirLine is the line that sets capture.dir, double-quoted.
func CaptureDirLine(dir string) string { return "dir: " + strconv.Quote(dir) }

// KeepDaysLine is the line that sets capture.keep_days, under capture:.
func KeepDaysLine(days int) string { return "keep_days: " + strconv.Itoa(days) }

// SetKeepDays returns text with capture.keep_days set to days, keeping every other line and
// what stands beside the key, or why it cannot do that safely. 0 is forever: the key's line
// becomes a comment, and a later number takes that line back. The last line gets its ending.
func SetKeepDays(text string, days int) (string, string) {
	b, why := scan(text)
	if why != "" {
		return "", why
	}
	on, off := -1, -1
	for i := b.at + 1; b.at >= 0 && i < b.end; i++ {
		ind, rest := indentOf(b.lines[i]), strings.TrimLeft(b.lines[i], " ")
		if b.child != "" && ind != b.child || ind == "" {
			continue
		}
		switch {
		case keepKey.MatchString(rest):
			if on >= 0 {
				return "", "it names keep_days twice"
			}
			on = i
		case off < 0 && keepOff.MatchString(rest):
			off = i
		}
	}
	switch {
	case on >= 0:
		ind, rest := indentOf(b.lines[on]), strings.TrimLeft(b.lines[on], " ")
		m := keepLine.FindStringSubmatch(rest)
		if m == nil {
			return "", "its keep_days is not a plain number"
		}
		if days == 0 {
			b.lines[on] = ind + "# " + rest
			break
		}
		gap := m[2]
		if gap == "" {
			gap = " "
		}
		b.lines[on] = ind + m[1] + gap + strconv.Itoa(days) + m[4]
	case days == 0:
		return text, "" // not set is forever already
	case off >= 0:
		m := keepOff.FindStringSubmatch(strings.TrimLeft(b.lines[off], " "))
		b.lines[off] = indentOf(b.lines[off]) + m[1] + " " + strconv.Itoa(days) + m[2]
	case b.at < 0:
		b.add("# How many days of data to keep; sessions with no activity for longer are deleted\n# (docs/capture.md, section 6).", KeepDaysLine(days))
	default:
		ind := b.child
		if ind == "" {
			ind = "  "
		}
		b.insert(ind + KeepDaysLine(days))
	}
	out := b.text()
	if !strings.HasSuffix(out, "\n") { // a number at the very end reads as one that was cut off
		if strings.Contains(out, "\r\n") {
			out += "\r"
		}
		out += "\n"
	}
	return out, ""
}
