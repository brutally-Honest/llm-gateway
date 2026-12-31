package config

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// accountsKey is ui.accounts: a map from a client's configuration folder to the name the
// user gives that account (spec 064). Its keys are paths, so it is set in the file only.
const accountsKey = "ui.accounts"

// maxAccountName is the longest account name, in characters: it is shown in a list row.
const maxAccountName = 40

// reservedAccountName is what a session with no known folder shows, so no account can have
// it as its name.
const reservedAccountName = "unknown"

// accountFolder is a folder as Accounts keeps it: from "~/" when it is under home ("" when
// it is not known), else absolute; without a slash at the end. ok is false for any other text.
func accountFolder(s, home string) (string, bool) {
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", false
	}
	if rest, ok := strings.CutPrefix(s, "~/"); ok {
		rest = filepath.Clean("/" + rest)
		return "~" + rest, rest != "/"
	}
	if !filepath.IsAbs(s) {
		return "", false
	}
	s = filepath.Clean(s)
	if home = filepath.Clean(home); filepath.IsAbs(home) && home != "/" {
		if rest, ok := strings.CutPrefix(s, home+"/"); ok {
			return "~/" + rest, true
		}
	}
	return s, s != "/"
}

// AccountPath is a folder of Accounts as a whole path; "" when home is needed and not known.
func AccountPath(folder, home string) string {
	rest, ok := strings.CutPrefix(folder, "~/")
	switch {
	case !ok:
		return folder
	case home == "":
		return ""
	}
	return filepath.Join(home, rest)
}

func validAccountName(s string) bool {
	return s != "" && s != reservedAccountName && strings.TrimSpace(s) == s &&
		utf8.RuneCountInString(s) <= maxAccountName && !strings.ContainsFunc(s, unicode.IsControl)
}

// applyAccounts checks and stores the file's account names. The error names the key and
// its line, never the folder or the name.
func applyAccounts(c *Config, path, home string, accounts map[string]string, lines map[string]int) error {
	for _, raw := range slices.Sorted(maps.Keys(accounts)) {
		fail := func(reason string) error {
			return &Error{Key: accountsKey, Source: path, Reason: reason, Line: lines[accountsKey+"."+raw]}
		}
		folder, ok := accountFolder(raw, home)
		if !ok || !validAccountName(accounts[raw]) {
			return fail(reasonInvalidValue)
		}
		if _, twice := c.Accounts[folder]; twice {
			return fail(reasonDuplicateKey)
		}
		if c.Accounts == nil {
			c.Accounts = map[string]string{}
		}
		c.Accounts[folder] = accounts[raw]
	}
	return nil
}

// walkUI checks the block under `ui`: scalar fields, plus `accounts` with one name per
// folder.
func (w *fileWalker) walkUI(k, v *yaml.Node) error {
	if v.Kind != yaml.MappingNode {
		return w.walkFlatBlock(k, v, uiKey, nil)
	}
	flat := *v
	flat.Content = nil
	for i := 0; i+1 < len(v.Content); i += 2 {
		fk, fv := v.Content[i], v.Content[i+1]
		if uiKey(fk.Value) != accountsKey {
			flat.Content = append(flat.Content, fk, fv)
			continue
		}
		if err := w.entry(accountsKey, fk, true); err != nil {
			return err
		}
		if isNullNode(fv) {
			continue
		}
		if fv.Kind != yaml.MappingNode {
			return w.fail(accountsKey, reasonInvalidType, fk.Line)
		}
		for j := 0; j+1 < len(fv.Content); j += 2 {
			folder, name := fv.Content[j], fv.Content[j+1]
			if folder.Kind != yaml.ScalarNode || name.Kind != yaml.ScalarNode || isNullNode(name) {
				return w.fail(accountsKey, reasonInvalidType, folder.Line)
			}
			key := accountsKey + "." + folder.Value
			if w.seen[key] {
				return w.fail(accountsKey, reasonDuplicateKey, folder.Line)
			}
			w.seen[key], w.lines[key] = true, folder.Line
		}
	}
	return w.walkFlatBlock(k, &flat, uiKey, stringFields(&uiFile{}))
}
