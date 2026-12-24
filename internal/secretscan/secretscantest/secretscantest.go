// Package secretscantest makes made-up secret values for tests (spec 063). Every value is
// built at run time from a seed, so no key-like text is written in the repo, and none of
// them opens anything.
package secretscantest

import (
	"encoding/base64"
	"math/rand/v2"
	"strings"
)

const (
	upper   = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	lower   = "abcdefghijklmnopqrstuvwxyz"
	digits  = "0123456789"
	alnum   = upper + lower + digits
	base32  = upper + "234567"
	base64s = alnum + "+/"
)

// makers build one value of each format secretscan knows, by its name.
var makers = []struct {
	name string
	make func(r func(alphabet string, n int) string) string
}{
	{"Anthropic key", func(r func(string, int) string) string {
		return "sk-ant-api" + r(digits, 2) + "-" + r(alnum, 93)
	}},
	{"OpenAI key", func(r func(string, int) string) string {
		return "sk-proj-" + r(alnum, 40) + "T3BlbkFJ" + r(alnum, 40)
	}},
	{"GitHub token", func(r func(string, int) string) string { return "ghp_" + r(alnum, 36) }},
	{"GitLab token", func(r func(string, int) string) string { return "glpat-" + r(alnum, 20) }},
	{"Slack token", func(r func(string, int) string) string {
		return "xoxb-" + r(digits, 12) + "-" + r(alnum, 24)
	}},
	{"Stripe key", func(r func(string, int) string) string { return "sk_live_" + r(alnum, 24) }},
	{"AWS access key", func(r func(string, int) string) string { return "AKIA" + r(base32, 16) }},
	{"private key", func(r func(string, int) string) string {
		const kind = "PRIVATE KEY"
		return "-----BEGIN " + kind + "-----\n" + r(base64s, 64) + "\n" + r(base64s, 64) + "\n-----END " + kind + "-----"
	}},
	{"JWT", func(r func(string, int) string) string {
		enc := base64.RawURLEncoding.EncodeToString
		return enc([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." +
			enc([]byte(`{"sub":"`+r(alnum, 16)+`"}`)) + "." + r(alnum, 43)
	}},
}

// Names lists the formats Value can make, in secretscan's order.
func Names() []string {
	out := make([]string, len(makers))
	for i, m := range makers {
		out[i] = m.name
	}
	return out
}

// Value is a made-up value of the named format, the same for the same seed. It panics on a
// name it does not know.
func Value(format string, seed uint64) string {
	src := rand.NewPCG(seed, seed)
	random := func(alphabet string, n int) string {
		var b strings.Builder
		for range n {
			b.WriteByte(alphabet[src.Uint64()%uint64(len(alphabet))])
		}
		return b.String()
	}
	for _, m := range makers {
		if m.name == format {
			return m.make(random)
		}
	}
	panic("secretscantest: unknown format " + format)
}
