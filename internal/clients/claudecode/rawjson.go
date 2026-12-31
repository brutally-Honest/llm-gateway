package claudecode

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
)

// The session file names its pieces by a hash of their JSON text, so the text is cut and put
// together as it is, never decoded and encoded again. Every function here takes JSON that
// json.Valid has accepted.

// maxJSONDepth is how deep a value is followed. Claude Code's own messages go a few levels
// down; a deeper one is not hashed, and so counts as a missing piece.
const maxJSONDepth = 128

var errDepth = errors.New("json too deep")

type member struct {
	key string
	raw json.RawMessage // the key as it is written, quotes included
	val json.RawMessage
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// valueEnd is the place just after the value that begins at i.
func valueEnd(b []byte, i int) int {
	depth := 0
	for ; i < len(b); i++ {
		switch b[i] {
		case '"':
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
			if depth == 0 {
				return min(i+1, len(b))
			}
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return i // the end of what a bare number or word stands in
			}
			if depth--; depth == 0 {
				return i + 1
			}
		case ',', ' ', '\t', '\n', '\r':
			if depth == 0 {
				return i
			}
		}
	}
	return i
}

// members are the members of an object in their order; ok is false for any other value.
func members(b []byte) (out []member, ok bool) {
	i := skipSpace(b, 0)
	if i >= len(b) || b[i] != '{' {
		return nil, false
	}
	for i = skipSpace(b, i+1); i < len(b) && b[i] != '}'; {
		end := valueEnd(b, i)
		m := member{raw: b[i:end]}
		if json.Unmarshal(m.raw, &m.key) != nil {
			return nil, false
		}
		i = skipSpace(b, skipSpace(b, end)+1) // past the colon
		end = valueEnd(b, i)
		m.val = b[i:end]
		out = append(out, m)
		if i = skipSpace(b, end); i < len(b) && b[i] == ',' {
			i = skipSpace(b, i+1)
		}
	}
	return out, true
}

// elements are the values of an array; ok is false for any other value.
func elements(b []byte) (out []json.RawMessage, ok bool) {
	i := skipSpace(b, 0)
	if i >= len(b) || b[i] != '[' {
		return nil, false
	}
	for i = skipSpace(b, i+1); i < len(b) && b[i] != ']'; {
		end := valueEnd(b, i)
		out = append(out, b[i:end])
		if i = skipSpace(b, end); i < len(b) && b[i] == ',' {
			i = skipSpace(b, i+1)
		}
	}
	return out, true
}

func joinObject(ms []member) json.RawMessage {
	out := []byte{'{'}
	for i, m := range ms {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(append(append(out, m.raw...), ':'), m.val...)
	}
	return append(out, '}')
}

func joinArray(vs []json.RawMessage) json.RawMessage {
	out := []byte{'['}
	for i, v := range vs {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, v...)
	}
	return append(out, ']')
}

// memberOf is the member of that name; nil when the object has none.
func memberOf(ms []member, key string) json.RawMessage {
	for _, m := range ms {
		if m.key == key {
			return m.val
		}
	}
	return nil
}

// setField replaces the member of that name, or adds it at the end.
func setField(ms []member, key string, val json.RawMessage) []member {
	for i := range ms {
		if ms[i].key == key {
			ms = slices.Clone(ms)
			ms[i].val = val
			return ms
		}
	}
	return append(slices.Clip(ms), member{key: key, raw: strconv.AppendQuote(nil, key), val: val})
}

// canonical adds b to dst with the keys of every object sorted and no space between tokens.
func canonical(dst, b []byte, depth int) ([]byte, error) {
	if depth > maxJSONDepth {
		return nil, errDepth
	}
	var err error
	if ms, ok := members(b); ok {
		slices.SortStableFunc(ms, func(a, b member) int { return bytes.Compare([]byte(a.key), []byte(b.key)) })
		dst = append(dst, '{')
		for i, m := range ms {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(append(dst, m.raw...), ':')
			if dst, err = canonical(dst, m.val, depth+1); err != nil {
				return nil, err
			}
		}
		return append(dst, '}'), nil
	}
	if vs, ok := elements(b); ok {
		dst = append(dst, '[')
		for i, v := range vs {
			if i > 0 {
				dst = append(dst, ',')
			}
			if dst, err = canonical(dst, v, depth+1); err != nil {
				return nil, err
			}
		}
		return append(dst, ']'), nil
	}
	return append(dst, bytes.TrimSpace(b)...), nil
}

type pieceHash [sha256.Size]byte

// hashOf is the name Claude Code gives a piece: the SHA-256 of its canonical JSON.
func hashOf(b []byte) (pieceHash, error) {
	c, err := canonical(make([]byte, 0, len(b)), b, 0)
	if err != nil {
		return pieceHash{}, err
	}
	return sha256.Sum256(c), nil
}
