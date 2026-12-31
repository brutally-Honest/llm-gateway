package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Editing JSON as text. The user's settings file is theirs: decoding and encoding it again
// would reorder keys and change their layout. So only the places of the values are read, and
// text is put in and taken out there; every other byte stays as it was.

// jnode is one value in the text, from start to end.
type jnode struct {
	kind       byte // '{', '[', '"', or 0 for any other scalar
	start, end int
	items      []jitem // an object's members or an array's elements
}

// jitem is one member or element: start is where its key (or its value) begins.
type jitem struct {
	start  int
	keyEnd int // 0 for an element
	key    string
	val    *jnode
}

func (n *jnode) member(key string) (int, *jnode) {
	for i, it := range n.items {
		if it.key == key {
			return i, it.val
		}
	}
	return -1, nil
}

var (
	errNotObject = errors.New("not a JSON object")
	errDupKey    = errors.New("a key is there twice")
	errNotJSON   = errors.New("not valid JSON")
)

var bom = []byte("\xef\xbb\xbf")

// parseSettings reads the places of every value in b, which may start with a byte order mark.
// The root must be an object, and no object may hold a key twice: which of the two counts is
// not ours to guess.
func parseSettings(b []byte) (*jnode, error) {
	i := 0
	if bytes.HasPrefix(b, bom) {
		i = len(bom)
	}
	if !json.Valid(b[i:]) {
		return nil, errNotJSON
	}
	p := jparser{b: b}
	n := p.value(p.skip(i))
	switch {
	case p.dup:
		return nil, errDupKey
	case n.kind != '{':
		return nil, errNotObject
	}
	return n, nil
}

// jparser walks text that json.Valid accepted, so it checks nothing itself.
type jparser struct {
	b   []byte
	dup bool
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (p *jparser) skip(i int) int {
	for i < len(p.b) && isSpace(p.b[i]) {
		i++
	}
	return i
}

func (p *jparser) stringEnd(i int) int {
	for i++; p.b[i] != '"'; i++ {
		if p.b[i] == '\\' {
			i++
		}
	}
	return i + 1
}

func (p *jparser) value(i int) *jnode {
	n := &jnode{start: i}
	switch p.b[i] {
	case '{', '[':
		n.kind = p.b[i]
		seen := map[string]bool{}
		j := p.skip(i + 1)
		for p.b[j] != '}' && p.b[j] != ']' {
			it := jitem{start: j}
			if n.kind == '{' {
				it.keyEnd = p.stringEnd(j)
				_ = json.Unmarshal(p.b[j:it.keyEnd], &it.key)
				p.dup = p.dup || seen[it.key]
				seen[it.key] = true
				j = p.skip(p.skip(it.keyEnd) + 1) // past the colon
			}
			it.val = p.value(j)
			n.items = append(n.items, it)
			if j = p.skip(it.val.end); p.b[j] == ',' {
				j = p.skip(j + 1)
			}
		}
		n.end = j + 1
	case '"':
		n.kind, n.end = '"', p.stringEnd(i)
	default:
		j := i
		for j < len(p.b) && !isSpace(p.b[j]) && !strings.ContainsRune(",]}", rune(p.b[j])) {
			j++
		}
		n.end = j
	}
	return n
}

// splice is b with b[from:to] replaced by text.
func splice(b []byte, from, to int, text string) []byte {
	return slices.Concat(b[:from], []byte(text), b[to:])
}

// spaceBefore is the white space that ends just before b[i].
func spaceBefore(b []byte, i int) string {
	j := i
	for j > 0 && isSpace(b[j-1]) {
		j--
	}
	return string(b[j:i])
}

// lineIndent is the white space that starts the line b[i] is on.
func lineIndent(b []byte, i int) string {
	start := bytes.LastIndexByte(b[:i], '\n') + 1
	j := start
	for j < i && (b[j] == ' ' || b[j] == '\t') {
		j++
	}
	return string(b[start:j])
}

// jstyle is how the file lays its JSON out.
type jstyle struct {
	multi           bool
	nl, unit, colon string
}

func styleOf(b []byte, root *jnode) jstyle {
	s := jstyle{multi: true, nl: "\n", unit: "  ", colon: ": "}
	if bytes.Contains(b, []byte("\r\n")) {
		s.nl = "\r\n"
	}
	if len(root.items) == 0 {
		return s
	}
	first := root.items[0]
	s.multi = bytes.IndexByte(b[root.start:root.end], '\n') >= 0
	if lead := spaceBefore(b, first.start); strings.Contains(lead, "\n") {
		// the step from the root's own line to its first member's
		indent := lead[strings.LastIndexByte(lead, '\n')+1:]
		if unit := strings.TrimPrefix(indent, lineIndent(b, root.start)); unit != "" {
			s.unit = unit
		}
	}
	if !s.multi && !bytes.HasPrefix(b[first.keyEnd:], []byte(": ")) {
		s.colon = ":"
	}
	return s
}

// jobj is an object to write, its members in order.
type jobj []jmember

type jmember struct {
	key string
	val any
}

// render writes v (a jobj, a list, a string or a number). With multi it takes several lines,
// each after the first starting with indent.
func (s jstyle) render(v any, indent string, multi bool) string {
	var open, close string
	var parts []string
	switch t := v.(type) {
	case jobj:
		open, close = "{", "}"
		for _, m := range t {
			parts = append(parts, quoteJSON(m.key)+s.colon+s.render(m.val, indent+s.unit, multi))
		}
	case []any:
		open, close = "[", "]"
		for _, x := range t {
			parts = append(parts, s.render(x, indent+s.unit, multi))
		}
	case string:
		return quoteJSON(t)
	default:
		out, _ := json.Marshal(t)
		return string(out)
	}
	if !multi {
		return open + strings.Join(parts, ",") + close
	}
	in := s.nl + indent + s.unit
	return open + in + strings.Join(parts, ","+in) + s.nl + indent + close
}

// quoteJSON is s as a JSON string, with &, < and > as they are.
func quoteJSON(s string) string {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(out.String(), "\n")
}

// appendItem puts a member (key not nil) or an element after the last one of n, laid out as
// that one is. An empty n is filled; inner is then the white space it held, for removeItem.
func appendItem(b []byte, s jstyle, n *jnode, key *string, v any) (out []byte, inner *string) {
	item := func(indent string, multi bool) string {
		t := s.render(v, indent, multi)
		if key != nil {
			t = quoteJSON(*key) + s.colon + t
		}
		return t
	}
	if len(n.items) == 0 {
		was := string(b[n.start+1 : n.end-1])
		text := item("", false)
		if s.multi {
			outer := lineIndent(b, n.start)
			text = s.nl + outer + s.unit + item(outer+s.unit, true) + s.nl + outer
		}
		return splice(b, n.start+1, n.end-1, text), &was
	}
	last := n.items[len(n.items)-1]
	lead := spaceBefore(b, last.start)
	multi := strings.Contains(lead, "\n")
	indent := lead[strings.LastIndexByte(lead, '\n')+1:]
	return splice(b, last.val.end, last.val.end, ","+lead+item(indent, multi)), nil
}

// removeItem takes out item k of n, with its comma: the exact opposite of appendItem. inner
// is what an n left empty holds.
func removeItem(b []byte, n *jnode, k int, inner string) []byte {
	switch {
	case len(n.items) == 1:
		return splice(b, n.start+1, n.end-1, inner)
	case k == len(n.items)-1:
		return splice(b, n.items[k-1].val.end, n.items[k].val.end, "")
	}
	return splice(b, n.items[k].start, n.items[k+1].start, "")
}

// replaceItem writes v in the place of element k of n.
func replaceItem(b []byte, s jstyle, n *jnode, k int, v any) []byte {
	it := n.items[k]
	lead := spaceBefore(b, it.start)
	indent := lead[strings.LastIndexByte(lead, '\n')+1:]
	return splice(b, it.val.start, it.val.end, s.render(v, indent, strings.Contains(lead, "\n")))
}
