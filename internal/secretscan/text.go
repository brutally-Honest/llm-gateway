package secretscan

import (
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
)

// format is one kind of key. Its value starts with one of prefixes, which are searched for
// as plain text; only where one is found does re, anchored there, decide. A generic rule
// such as "password=" is left out on purpose: it would flag code and docs all day.
type format struct {
	name     string
	prefixes []string
	re       *regexp.Regexp
	check    func(match string) bool // nil is no further check
}

// maxValue is how much text after a prefix a pattern reads, so one long line costs little.
const maxValue = 4096

// formats are the known key formats: fixed prefixes, and a length or a marker inside.
var formats = []format{
	{"Anthropic key", []string{"sk-ant-"},
		regexp.MustCompile(`^sk-ant-[a-z]{3,8}[0-9]{2}-[A-Za-z0-9_-]{80,}`), nil},
	{"OpenAI key", []string{"sk-"}, // T3BlbkFJ is in the middle of every OpenAI key
		regexp.MustCompile(`^sk-(?:(?:proj|svcacct|admin|None)-)?[A-Za-z0-9_-]{20,}T3BlbkFJ[A-Za-z0-9_-]{20,}`), nil},
	{"GitHub token", []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
		regexp.MustCompile(`^(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59})`), nil},
	{"GitLab token", []string{"glpat-", "gldt-", "glrt-", "glptt-", "glcbt-", "gloas-", "glsoat-", "glagent-"},
		regexp.MustCompile(`^gl(?:pat|dt|rt|ptt|cbt|oas|soat|agent)-[A-Za-z0-9_-]{20,}`), nil},
	{"Slack token", []string{"xoxb-", "xoxp-", "xoxa-", "xoxr-", "xoxs-", "xoxe-", "xoxe.", "xapp-"},
		regexp.MustCompile(`^(?:xox[bpars]-[0-9]{8,}-[A-Za-z0-9-]{20,}|xoxe[.-][A-Za-z0-9.-]{40,}|xapp-[0-9]-[A-Z0-9]{8,}-[0-9]{8,}-[a-f0-9]{32,})`), nil},
	{"Stripe key", []string{"sk_live_", "rk_live_", "sk_test_", "rk_test_", "whsec_"},
		regexp.MustCompile(`^(?:[sr]k_(?:live|test)_[A-Za-z0-9]{24,}|whsec_[A-Za-z0-9+/]{32,})`), nil},
	{"AWS access key", []string{"AKIA", "ASIA"},
		regexp.MustCompile(`^A[KS]IA[A-Z2-7]{16}`), notExample},
	{"private key", []string{"-----BEGIN "},
		regexp.MustCompile(`^-----BEGIN (?:[A-Z0-9]+ ){0,2}PRIVATE KEY(?: BLOCK)?-----(?s:.{0,200}?)[A-Za-z0-9+/=]{40,}`), nil},
	{"JWT", []string{"eyJ"},
		regexp.MustCompile(`^eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{20,}`), isJWT},
}

// notExample leaves out the key ids AWS uses in its own documents, which end in EXAMPLE.
func notExample(m string) bool { return !strings.HasSuffix(m, "EXAMPLE") }

// isJWT reports whether a token's first part is a JWT header: JSON that names an algorithm.
func isJWT(m string) bool {
	head, _, _ := strings.Cut(m, ".")
	raw, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return false
	}
	var h struct {
		Alg string `json:"alg"`
	}
	return json.Unmarshal(raw, &h) == nil && h.Alg != ""
}

// wordByte is a byte that can be inside a key, so a match next to one is a part of
// something longer and not a key.
func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// in reports whether text holds a value of format f.
func (f *format) in(text string) bool {
	for _, p := range f.prefixes {
		for from := 0; ; {
			i := strings.Index(text[from:], p)
			if i < 0 {
				break
			}
			at := from + i
			from = at + len(p)
			// a line break written as \n inside JSON is no part of the word before the key
			if at > 0 && wordByte(text[at-1]) && (at < 2 || text[at-2] != '\\') {
				continue
			}
			window := text[at:min(len(text), at+maxValue)]
			m := f.re.FindString(window)
			// a value longer than the window fills it, and is not cut short by a word byte
			if m == "" || len(m) < len(window) && wordByte(window[len(m)]) {
				continue
			}
			if f.check == nil || f.check(m) {
				return true
			}
		}
	}
	return false
}

// Find names the kinds of secret text holds, each once, the known formats first. It never
// returns a value.
func (r *Rules) Find(text string) []string {
	if r == nil || text == "" {
		return nil
	}
	var out []string
	for i := range formats {
		if formats[i].in(text) {
			out = append(out, formats[i].name)
		}
	}
	for _, p := range r.patterns {
		if p.re.MatchString(text) {
			out = append(out, p.name)
		}
	}
	return out
}
