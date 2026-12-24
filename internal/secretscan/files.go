// Package secretscan says what looks like a secret: which paths are secret files, and which
// texts hold a value in a known key format (spec 063). It returns names of what it found,
// never the value or a part of it. It keeps nothing and logs nothing.
package secretscan

import (
	"path"
	"regexp"
	"strings"
)

// defaultFiles are the secret files known without any setting. A pattern with no slash is
// matched against a path's last part; one with a slash against its last parts.
var defaultFiles = []string{
	".env", ".env.*",
	"*.pem", "*.key", "*.p12", "*.pfx", "*.keystore",
	"id_rsa*", "id_ed25519*", "id_ecdsa*",
	".aws/credentials", ".netrc", ".npmrc", ".pypirc", ".git-credentials",
	"kubeconfig", ".kube/config",
	"credentials.json", "service-account*.json",
}

// defaultIgnored are files that match defaultFiles and hold no secret: templates made to
// be shared.
var defaultIgnored = []string{".env.example", ".env.sample", ".env.template"}

// ValidPath reports whether p can be an extra or ignored path: a pattern path.Match reads,
// on one line, that does not match every file.
func ValidPath(p string) bool {
	if strings.TrimSpace(p) != p || strings.ContainsAny(p, "\n\r\x00") {
		return false
	}
	if _, err := path.Match(p, ""); err != nil {
		return false
	}
	return strings.Trim(p, "*?/.~") != ""
}

// matchPath reports whether file, a path or a name, matches pattern: a name alone against
// the last part, a relative path against the last parts, a path from / or ~ against the
// whole path. A pattern that ends in a slash matches every file under that folder.
func matchPath(pattern, file, home string) bool {
	if rest, ok := strings.CutPrefix(pattern, "~/"); ok && home != "" {
		pattern = strings.TrimSuffix(home, "/") + "/" + rest
	}
	if rest, ok := strings.CutPrefix(file, "~/"); ok && home != "" {
		file = strings.TrimSuffix(home, "/") + "/" + rest
	}
	rooted := strings.HasPrefix(pattern, "/")
	folder := strings.HasSuffix(pattern, "/")
	want := strings.Split(strings.Trim(pattern, "/"), "/")
	got := strings.Split(strings.Trim(file, "/"), "/")
	if rooted && !strings.HasPrefix(file, "/") {
		return false
	}
	at := func(i int) bool { // want matches the parts of got from i
		for j, w := range want {
			if ok, _ := path.Match(w, got[i+j]); !ok {
				return false
			}
		}
		return true
	}
	last := len(got) - len(want)
	switch {
	case last < 0:
		return false
	case rooted && folder:
		return last > 0 && at(0)
	case rooted:
		return last == 0 && at(0)
	case folder:
		for i := range last { // at least one part follows the folder
			if at(i) {
				return true
			}
		}
		return false
	}
	return at(last)
}

func matchAny(patterns []string, file, home string) bool {
	for _, p := range patterns {
		if matchPath(p, file, home) {
			return true
		}
	}
	return false
}

// SecretFile reports whether p, a path, a file name or a glob, names a secret file. A path
// the user ignores never does; an extra path of the user's always does otherwise.
func (r *Rules) SecretFile(p string) bool {
	if r == nil || p == "" || strings.HasSuffix(p, "/") {
		return false
	}
	// ".env*" is a glob that finds .env: the stars at its end stand for nothing too
	if t := strings.TrimRight(p, "*"); t != p && t != "" && !strings.HasSuffix(t, "/") && r.SecretFile(t) {
		return true
	}
	switch {
	case matchAny(r.ignored, p, r.home):
		return false
	case matchAny(r.extra, p, r.home):
		return true
	}
	return matchAny(defaultFiles, p, r.home) && !matchAny(defaultIgnored, p, r.home)
}

// wordEnd splits a shell command into words that may be paths: at spaces, quotes, the
// shell's operators, and the characters that join a path to an option, a host or a list.
const wordEnd = " \t\r\n\"'`;|&<>=:,@{}"

// homeVar writes the shell's home variable as the "~" a path shows.
var homeVar = strings.NewReplacer("${HOME}/", "~/", "$HOME/", "~/")

// heredoc is the start of a here-document, with its end word.
var heredoc = regexp.MustCompile(`<<-?[ \t]*(["']?)([A-Za-z_][A-Za-z0-9_]*)["']?`)

// CommandFiles lists the secret files a shell command names, as written there and each
// once, with $HOME as ~. The words of a here-document are text or code far more often than
// file names, so there a word counts only when it holds a slash or is a dot file: ".env"
// and "certs/server.pem" do, "event.key" does not.
func (r *Rules) CommandFiles(command string) []string {
	if r == nil {
		return nil
	}
	command = homeVar.Replace(command)
	var out []string
	seen := map[string]bool{}
	scan := func(text string, strict bool) {
		eachWord(text, func(raw string, before, after byte) {
			w := strings.TrimRight(strings.TrimPrefix(raw, "$("), ").]")
			base := path.Base(w)
			if w == "" || seen[w] || strings.ContainsAny(base, "()[]$\\") {
				return
			}
			bare := !strings.Contains(w, "/") && !strings.HasPrefix(w, ".")
			if bare && strict || base == ".key" || base == ".pem" || // jq '.key' names no file
				bare && strings.HasSuffix(w, ".key") && (len(w) < len("ab.key") || raw != w || !argument(before, after)) {
				return
			}
			if r.SecretFile(w) {
				seen[w] = true
				out = append(out, w)
			}
		})
	}
	for command != "" {
		loc := heredoc.FindStringSubmatchIndex(command)
		if loc == nil {
			scan(command, false)
			break
		}
		line := strings.IndexByte(command[loc[1]:], '\n')
		if line < 0 {
			scan(command, false)
			break
		}
		start := loc[1] + line + 1
		scan(command[:start], false)
		body, rest := cutHeredoc(command[start:], command[loc[4]:loc[5]])
		scan(body, true)
		command = rest
	}
	return out
}

// eachWord calls f for every word of a command, with the bytes around it, 0 at the ends.
func eachWord(text string, f func(word string, before, after byte)) {
	start := 0
	for i := 0; i <= len(text); i++ {
		if i < len(text) && strings.IndexByte(wordEnd, text[i]) < 0 {
			continue
		}
		if i > start {
			var before, after byte
			if start > 0 {
				before = text[start-1]
			}
			if i < len(text) {
				after = text[i]
			}
			f(text[start:i], before, after)
		}
		start = i + 1
	}
}

// argument reports whether a word between these bytes stands alone, as a file name does.
// "item.key" in code given to a command is far more often a field: "=>item.key", "{x.key}".
func argument(before, after byte) bool {
	const alone = "\x00 \t\n\"'=:"
	return strings.IndexByte(alone, before) >= 0 && strings.IndexByte(alone+";|&", after) >= 0
}

// cutHeredoc splits text after a here-document's first line at the line that is its end
// word; without one, all of it is the document.
func cutHeredoc(text, end string) (body, rest string) {
	off := 0
	for _, l := range strings.SplitAfter(text, "\n") {
		if strings.TrimSpace(l) == end {
			return text[:off], text[off+len(l):]
		}
		off += len(l)
	}
	return text, ""
}
