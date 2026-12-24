package secretscan_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/secretscan"
)

func rulesOf(t *testing.T, o secretscan.Options) *secretscan.Rules {
	t.Helper()
	r, err := secretscan.New(o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// AC4: the secret files known without any setting, and the names close to them that are not.
func TestSecretFile_Defaults(t *testing.T) {
	r := rulesOf(t, secretscan.Options{Home: "/home/u"})
	for _, p := range []string{
		".env", "/w/app/.env", "a/b/.env.local", ".env.production",
		"server.pem", "/etc/tls/server.key", "app.p12", "app.pfx", "release.keystore",
		"id_rsa", "~/.ssh/id_rsa", "/home/u/.ssh/id_ed25519", "id_ecdsa", "id_rsa.pub", "id_rsa_work",
		"~/.aws/credentials", "/home/u/.aws/credentials", ".netrc", "/w/.npmrc", ".pypirc", ".git-credentials",
		"kubeconfig", "~/.kube/config", "credentials.json", "gcp/service-account-prod.json", "service-account.json",
		// a glob that finds one
		".env*", "**/.env", "**/*.pem", "*.key", "/w/.env.*",
	} {
		if !r.SecretFile(p) {
			t.Errorf("SecretFile(%q) = false, want true", p)
		}
	}
	for _, p := range []string{
		"", "/", ".env.example", "a/.env.sample", ".env.template", "env", "environment.ts", "a.env", ".envrc", ".env/",
		"credentials", "aws/credentials", ".git/config", "config", "kubeconfig.go", "credentials.json.md",
		"monkey", "key", "pem.go", "server.pem.txt", "my_id_rsa_notes.md", "service-accounts.md",
		"*", "**/*", "**/*.go", "/w/**", "src/",
	} {
		if r.SecretFile(p) {
			t.Errorf("SecretFile(%q) = true, want false", p)
		}
	}
}

// AC7: the user's own paths in each form, and the ones to ignore, which win.
func TestSecretFile_ExtraAndIgnored(t *testing.T) {
	r := rulesOf(t, secretscan.Options{
		Home:        "/home/u",
		ExtraPaths:  []string{"*.vault", "conf/token", "/srv/one", "~/two", "private/", "/abs/dir/"},
		IgnorePaths: []string{"*.pub", "/w/testdata/", "~/.npmrc", "private/readme.md"},
	})
	for p, want := range map[string]bool{
		"/any/a.vault": true, "/w/conf/token": true, "/w/token": false, "/w/xconf/token": false,
		"/srv/one": true, "/x/srv/one": false, "srv/one": false,
		"~/two": true, "/home/u/two": true, "/home/v/two": false,
		"/w/private/a/b.txt": true, "private/x": true, "/w/private": false, "/abs/dir/x/y": true, "/abs/dir": false, "/w/abs/dir/x": false,
		"id_rsa.pub": false, "id_rsa": true, "/w/testdata/server.pem": false, "/w/server.pem": true,
		"/home/u/.npmrc": false, "/w/.npmrc": true, "/w/private/readme.md": false,
	} {
		if got := r.SecretFile(p); got != want {
			t.Errorf("SecretFile(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestValidPath(t *testing.T) {
	for p, want := range map[string]bool{
		"a.txt": true, "*.vault": true, "a/b": true, "~/x": true, "/x/": true, "[ab].txt": true,
		"": false, "*": false, "**/*": false, "/": false, "~/": false, "./": false, "[": false, " a": false, "a\nb": false,
	} {
		if got := secretscan.ValidPath(p); got != want {
			t.Errorf("ValidPath(%q) = %v, want %v", p, got, want)
		}
	}
}

// AC3, E5: the secret files a shell command names, each once, and what only looks like one.
func TestCommandFiles(t *testing.T) {
	r := rulesOf(t, secretscan.Options{Home: "/home/u"})
	for cmd, want := range map[string]string{
		"cat .env":                                                  ".env",
		"cat ./.env | grep PORT":                                    "./.env",
		"source .env && npm start":                                  ".env",
		". .env; echo done":                                         ".env",
		"cat .env .env.local .env":                                  ".env .env.local",
		"scp -i ~/.ssh/id_rsa a host:b":                             "~/.ssh/id_rsa",
		"curl --cert=server.pem https://x.test":                     "server.pem",
		"docker run --env-file=.env img":                            ".env",
		"docker run -v /w/tls.key:/etc/tls.key img":                 "/w/tls.key /etc/tls.key",
		"cat $HOME/.aws/credentials":                                "~/.aws/credentials",
		"cat ${HOME}/.kube/config":                                  "~/.kube/config",
		`cat "certs/server.key"`:                                    "certs/server.key",
		"echo $(cat .env)":                                          ".env",
		"ls\ncat .env":                                              ".env",
		"KUBECONFIG=~/.kube/config kubectl get po":                  "~/.kube/config",
		"cat <<EOF > .env\nPORT=1\nEOF":                             ".env",
		"cat <<'EOF' > a.js\nif (event.key) {}\nEOF\ncat .env":      ".env",
		"python3 - <<'PY'\nopen('certs/server.pem')\nx = e.key\nPY": "certs/server.pem",
		// none
		"git status":                       "",
		"cp .env.example x":                "",
		"jq '.key' data.json":              "",
		"jq '.items[].key' data.json":      "",
		"jq '.[0].key' data.json":          "",
		"node -e 'on(e => e.key)'":         "",
		"cat <<EOF > a.js\nevent.key\nEOF": "",
		"cat environment.ts":               "",
		"echo ${ENV.key}":                  "",
		"node -e 'a.map(item=>item.key)'":  "",
	} {
		if got := strings.Join(r.CommandFiles(cmd), " "); got != want {
			t.Errorf("CommandFiles(%q) = %q, want %q", cmd, got, want)
		}
	}
}

// AC8: nil rules are the switch turned off. The key changes with every setting (D3).
func TestRules_NilAndKey(t *testing.T) {
	var off *secretscan.Rules
	if off.SecretFile(".env") || off.CommandFiles("cat .env") != nil || off.Key() != "off" {
		t.Error("nil rules find something")
	}
	keys := []string{off.Key()}
	for _, o := range []secretscan.Options{
		{}, {ExtraPaths: []string{"a"}}, {IgnorePaths: []string{"a"}}, {Home: "/h"},
		{Patterns: []secretscan.Pattern{{Name: "n", Expr: "x1"}}}, {Patterns: []secretscan.Pattern{{Name: "n", Expr: "x2"}}},
	} {
		k := rulesOf(t, o).Key()
		if slices.Contains(keys, k) {
			t.Errorf("options %+v have the key of others", o)
		}
		if k != rulesOf(t, o).Key() {
			t.Error("the same options gave two keys")
		}
		keys = append(keys, k)
	}
}

func TestNew_Invalid(t *testing.T) {
	for _, o := range []secretscan.Options{
		{ExtraPaths: []string{"zzbad["}}, {IgnorePaths: []string{"*"}},
		{Patterns: []secretscan.Pattern{{Name: "", Expr: "zzbad"}}}, {Patterns: []secretscan.Pattern{{Name: "n", Expr: "(zzbad)*"}}},
	} {
		if _, err := secretscan.New(o); err == nil || strings.Contains(err.Error(), "zzbad") {
			t.Errorf("New(%+v) error = %v, want one without the value", o, err)
		}
	}
}
