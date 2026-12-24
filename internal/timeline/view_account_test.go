package timeline_test

import (
	"reflect"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// accountRules reads a hook payload that is nothing but its folder.
type accountRules struct{ viewRules }

func (accountRules) AccountFolder(p []byte) (string, bool) { return string(p), len(p) > 0 }

// accountView builds a view from hooks whose payloads name the given folders, "" for none.
// Each hook is received at its own second; the hooks are given latest first.
func accountView(rules timeline.ViewRules, orgs []string, hooks map[float64]string) timeline.Account {
	f := newFake()
	for sec, folder := range hooks {
		f.vhook(core.PhasePrompt, "", "", sec, func(h *store.HookRow) {
			if folder != "" {
				h.PayloadHash = f.put(folder)
			}
		})
	}
	return timeline.BuildView(timeline.ViewInput{
		Session: store.SessionRow{PrincipalID: "p", Client: "c", SessionKey: "k"},
		Hooks:   f.hooks, Rules: rules, Orgs: orgs, Home: "/home/u",
		Content: func(h string) []byte { return f.contents[h] },
	}).Overview.Account
}

// AC1, AC3, AC4, E4, E5: the view's account comes from the first hook that names a folder
// and from the organisations given.
func TestBuildView_Account(t *testing.T) {
	cases := []struct {
		name  string
		rules timeline.ViewRules
		orgs  []string
		hooks map[float64]string
		want  timeline.Account
	}{
		{"under home", accountRules{}, nil, map[float64]string{1: "/home/u/.agent"},
			timeline.Account{Label: "~/.agent", Folder: "~/.agent", FolderFull: "/home/u/.agent", Orgs: []string{}}},
		{"outside home", accountRules{}, []string{"org aaaaaa"}, map[float64]string{1: "/srv/cc"},
			timeline.Account{Label: "/srv/cc", Folder: "/srv/cc", FolderFull: "/srv/cc", Orgs: []string{"org aaaaaa"}}},
		{"the first hook that names one", accountRules{}, nil, map[float64]string{1: "", 2: "/srv/first", 3: "/srv/later", 4: "/srv/last"},
			timeline.Account{Label: "/srv/first", Folder: "/srv/first", FolderFull: "/srv/first", Orgs: []string{}}},
		{"no hook names one", accountRules{}, nil, map[float64]string{1: ""},
			timeline.Account{Label: "unknown", Orgs: []string{}}},
		{"E5 no hooks, two organisations in order", accountRules{}, []string{"org bbbbbb", "org aaaaaa"}, nil,
			timeline.Account{Label: "unknown", Orgs: []string{"org bbbbbb", "org aaaaaa"}}},
		{"rules that read no folder", viewRules{}, nil, map[float64]string{1: "/srv/cc"},
			timeline.Account{Label: "unknown", Orgs: []string{}}},
		{"no rules", nil, nil, map[float64]string{1: "/srv/cc"},
			timeline.Account{Label: "unknown", Orgs: []string{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := accountView(tc.rules, tc.orgs, tc.hooks); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Account = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// AC2: the user's name for the folder, whole or with "~", is the label and the folder stays.
func TestAccount_Named(t *testing.T) {
	a := timeline.AccountOf("/home/u/.agent", "/home/u", nil)
	for _, key := range []string{"~/.agent", "/home/u/.agent"} {
		got := a.Named(map[string]string{key: "work"})
		if got.Label != "work" || got.Name != "work" || got.Folder != "~/.agent" || got.FolderFull != "/home/u/.agent" {
			t.Errorf("Named(%s) = %+v", key, got)
		}
	}
	for _, names := range []map[string]string{nil, {"~/.other": "x"}, {"": "x"}} {
		if got := a.Named(names); got.Label != "~/.agent" || got.Name != "" {
			t.Errorf("Named(%v) = %+v, want it unnamed", names, got)
		}
	}
	// AC3: an account with no folder takes no name
	if got := timeline.AccountOf("", "/home/u", nil).Named(map[string]string{"": "x"}); got.Label != "unknown" || got.Name != "" {
		t.Errorf("unknown account named: %+v", got)
	}
}

// AC6, E3, E6: a filter value names an account by its label or its folder in either form;
// two folders with one name are both found by it.
func TestAccount_Is(t *testing.T) {
	names := map[string]string{"~/.agent": "work", "/srv/cc": "work"}
	a := timeline.AccountOf("/home/u/.agent", "/home/u", nil).Named(names)
	b := timeline.AccountOf("/srv/cc", "/home/u", nil).Named(names)
	none := timeline.AccountOf("", "/home/u", nil)
	for _, v := range []string{"work", "~/.agent", "/home/u/.agent"} {
		if !a.Is(v) {
			t.Errorf("a.Is(%q) = false", v)
		}
		if none.Is(v) {
			t.Errorf("unknown.Is(%q) = true", v)
		}
	}
	if !b.Is("work") || !b.Is("/srv/cc") || b.Is("~/.agent") {
		t.Errorf("b = %+v", b)
	}
	for _, v := range []string{"", "Work", "wor", "~/.agent/", "unknown", "nothing"} {
		if a.Is(v) {
			t.Errorf("a.Is(%q) = true", v)
		}
	}
	if !none.Is("unknown") || none.Is("") {
		t.Errorf("unknown account: Is(unknown) %v, Is(empty) %v", none.Is("unknown"), none.Is(""))
	}
}
