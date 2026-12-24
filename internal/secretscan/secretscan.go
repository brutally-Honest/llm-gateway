package secretscan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Pattern is a text pattern of the user's own: a name to show and an RE2 expression.
type Pattern struct{ Name, Expr string }

// Options are the user's additions to the built-in rules.
type Options struct {
	ExtraPaths  []string  // paths that are secret files too
	IgnorePaths []string  // paths that never are
	Patterns    []Pattern // text formats beside the built-in ones
	Home        string    // what "~/" stands for in a path; "" leaves it as it is
}

type pattern struct {
	name string
	re   *regexp.Regexp
}

// Rules are the rules in force. A nil *Rules is the switch turned off: it finds nothing.
type Rules struct {
	extra, ignored []string
	patterns       []pattern
	home           string
	key            string
}

// maxName is the longest name of a user's pattern, in characters.
const maxName = 40

// ValidName reports whether s can name a pattern: it is shown on the page, so it is one
// short line.
func ValidName(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.RuneCountInString(s) <= maxName &&
		!strings.ContainsFunc(s, unicode.IsControl)
}

// ValidPattern reports whether expr can be a pattern: RE2 syntax that does not match the
// empty text, which would flag everything.
func ValidPattern(expr string) bool {
	re, err := regexp.Compile(expr)
	return err == nil && expr != "" && !re.MatchString("")
}

// New returns the rules for o. The error names no value.
func New(o Options) (*Rules, error) {
	r := &Rules{extra: o.ExtraPaths, ignored: o.IgnorePaths, home: o.Home}
	for _, p := range append(append([]string{}, o.ExtraPaths...), o.IgnorePaths...) {
		if !ValidPath(p) {
			return nil, errors.New("secretscan: invalid path pattern")
		}
	}
	for _, p := range o.Patterns {
		if !ValidName(p.Name) || !ValidPattern(p.Expr) {
			return nil, errors.New("secretscan: invalid text pattern")
		}
		r.patterns = append(r.patterns, pattern{p.Name, regexp.MustCompile(p.Expr)})
	}
	raw, _ := json.Marshal(o) // strings only: it cannot fail
	sum := sha256.Sum256(raw)
	r.key = hex.EncodeToString(sum[:8])
	return r, nil
}

// Key names the settings in force, for a cache whose content depends on them: "off" for
// nil rules. The built-in rules are not in it: they change only with the program.
func (r *Rules) Key() string {
	if r == nil {
		return "off"
	}
	return r.key
}
