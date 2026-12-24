package timeline

import "github.com/brutally-honest/llm-gateway/internal/store"

// AccountFolderReader is optional on ViewRules: it reads, from a hook payload, the client's
// configuration folder the session ran with (spec 064). A user with two accounts keeps one
// folder for each, so the folder names the account.
type AccountFolderReader interface {
	AccountFolder(payload []byte) (string, bool)
}

// UnknownAccount labels a session with no hook that names a configuration folder.
const UnknownAccount = "unknown"

// Account says which of the user's accounts a session belongs to.
type Account struct {
	// Label is what to show: the user's name for the folder, else the folder, else "unknown".
	Label string `json:"label"`
	// Name is the user's name for the folder (config ui.accounts); "" when it has none.
	Name string `json:"name,omitempty"`
	// Folder is the client's configuration folder with the home folder as "~", FolderFull
	// the whole path; "" when no hook named one.
	Folder     string `json:"folder,omitempty"`
	FolderFull string `json:"folder_full,omitempty"`
	// Orgs are short labels of the organisations the provider's responses named, in the
	// order they were seen: made from the id, never the id or a part of it.
	Orgs []string `json:"orgs"`
}

// AccountOf is the account of a configuration folder, not yet named by the user.
func AccountOf(folder, home string, orgs []string) Account {
	a := Account{Label: UnknownAccount, FolderFull: folder, Folder: FolderDisplay(folder, home), Orgs: orgs}
	if a.Orgs == nil {
		a.Orgs = []string{}
	}
	if a.Folder != "" {
		a.Label = a.Folder
	}
	return a
}

// Named is the account with the name the user gave its folder. names maps a folder, whole
// or with "~", to its name.
func (a Account) Named(names map[string]string) Account {
	for _, f := range []string{a.FolderFull, a.Folder} {
		if n := names[f]; f != "" && n != "" {
			a.Name, a.Label = n, n
			break
		}
	}
	return a
}

// Is reports whether an account filter's value names this account: its label, or its
// folder in either form.
func (a Account) Is(value string) bool {
	return value == a.Label || value != "" && (value == a.Folder || value == a.FolderFull)
}

// accountFolder is the configuration folder of the session's first hook that names one.
func (b *builder) accountFolder(hooks []store.HookRow) string {
	r, ok := b.in.Rules.(AccountFolderReader)
	if !ok {
		return ""
	}
	for _, h := range sortHooks(hooks) {
		if f, ok := r.AccountFolder(b.content(h.PayloadHash)); ok {
			return f
		}
	}
	return ""
}
