package secretscan_test

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/secretscan/secretscantest"
)

// AC5: a value of each format is found wherever it stands in a text, as its own format only.
func TestFind_EachFormat(t *testing.T) {
	r := rulesOf(t, secretscan.Options{})
	for _, name := range secretscantest.Names() {
		for seed := range uint64(20) {
			v := secretscantest.Value(name, seed)
			inJSON, _ := json.Marshal("first line\n" + v + "\nlast line")
			for where, text := range map[string]string{
				"alone": v, "in a sentence": "use " + v + " for it.", "after =": "TOKEN=" + v + "\n", "quoted": `x: "` + v + `",`,
				"in JSON": string(inJSON), "after a long text": strings.Repeat("word ", 10_000) + v,
			} {
				if got := r.Find(text); !slices.Equal(got, []string{name}) {
					t.Fatalf("%s, seed %d, %s: Find = %q", name, seed, where, got)
				}
			}
		}
	}
}

// AC5: what only looks like a key is none: too short, a part of a longer word, no marker.
func TestFind_LooksLikeAKey(t *testing.T) {
	r := rulesOf(t, secretscan.Options{})
	aws := secretscantest.Value("AWS access key", 1)
	pem := secretscantest.Value("private key", 1)
	header, _, _ := strings.Cut(pem, "\n")
	noAlg := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"something"}`))
	_, jwtRest, _ := strings.Cut(secretscantest.Value("JWT", 1), ".")
	texts := map[string]string{
		"AWS inside a word":        "X" + aws,
		"AWS with more after it":   aws + "Q",
		"AWS documentation id":     aws[:13] + "EXAMPLE", // E6
		"private key header alone": header,
		"header in a pattern":      "match " + header + " or fail",
		"public key":               strings.ReplaceAll(pem, "PRIVATE", "PUBLIC"),
		"JWT without alg":          noAlg + "." + jwtRest,
		"generic password":         "password=hunter2-and-more-of-it api_key: abcdefabcdefabcdefabcdef",
		"a css class":              "sk-button sk-loading-indicator-for-the-long-page-of-many-things",
		"a git hash":               strings.Repeat("0a1b2c3d", 5),
	}
	for _, name := range secretscantest.Names() {
		if v := secretscantest.Value(name, 2); name != "private key" {
			texts[name+" cut short"] = v[:min(len(v)/2, 18)]
		}
	}
	for what, text := range texts {
		if got := r.Find(text); got != nil {
			t.Errorf("%s: Find = %q, want none", what, got)
		}
	}
}

// AC5, AC6, AC7: several kinds are named once each, the user's patterns by their names, and
// no name holds a part of a value. Nil rules find nothing (AC8).
func TestFind_NamesOnly(t *testing.T) {
	r := rulesOf(t, secretscan.Options{Patterns: []secretscan.Pattern{{Name: "Acme token", Expr: `acme_[a-z]{8}`}}})
	aws, gh := secretscantest.Value("AWS access key", 3), secretscantest.Value("GitHub token", 3)
	text := gh + " " + aws + " acme_abcdefgh " + secretscantest.Value("AWS access key", 4)
	got := r.Find(text)
	if want := []string{"GitHub token", "AWS access key", "Acme token"}; !slices.Equal(got, want) {
		t.Errorf("Find = %q, want %q", got, want)
	}
	if s := strings.Join(got, " "); strings.Contains(s, aws[4:10]) || strings.Contains(s, gh[4:10]) || strings.Contains(s, "abcdefgh") {
		t.Errorf("Find = %q holds a part of a value", got)
	}
	var off *secretscan.Rules
	if off.Find(text) != nil {
		t.Error("nil rules find something")
	}
}

// AC12: the repo's recorded traffic and docs hold no key, so every hit in them is a false
// alarm.
func TestFind_NoFalseAlarmInTheRepo(t *testing.T) {
	r := rulesOf(t, secretscan.Options{})
	files := 0
	for _, dir := range []string{"../../testdata", "../../docs", "../effects/testdata", "../clients/claudecode/testdata",
		"../install/testdata", "../protocols/anthropic/testdata"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || r.SecretFile(p) {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			files++
			if got := r.Find(string(b)); got != nil {
				t.Errorf("%s: %q", p, got)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 50 {
		t.Fatalf("read %d files; the folders have moved", files)
	}
}
