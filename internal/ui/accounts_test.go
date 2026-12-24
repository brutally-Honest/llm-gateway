package ui

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// acctRules are testRules that also read the account's folder off a hook payload, as a
// client profile may do.
type acctRules struct{ testRules }

func (acctRules) AccountFolder(payload []byte) (string, bool) {
	var v struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if json.Unmarshal(payload, &v) != nil {
		return "", false
	}
	folder, _, ok := strings.Cut(v.TranscriptPath, "/projects/")
	return folder, ok
}

// testOrgLabel stands for an adapter's label: the header's value after "org ".
func testOrgLabel(protocol string, h http.Header) string {
	if id := h.Get("X-Test-Org"); protocol == "test" && id != "" {
		return "org " + id
	}
	return ""
}

var accountNames = map[string]string{"~/.agent": "work", "~/.agent-personal": "personal", "/srv/work2": "work"}

type acctEnv struct {
	*apiEnv
	d Deps
}

func newAcctEnv(t *testing.T, names map[string]string, cache *DigestCache) *acctEnv {
	t.Helper()
	t.Setenv("HOME", "/home/u")
	base := newAPIEnv(t)
	r, err := store.OpenReader(base.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	d := Deps{Addr: addr, Reader: r, Rules: map[string]ClientRules{"cc": acctRules{}}, Digests: cache,
		Accounts: names, OrgLabel: testOrgLabel, Now: func() time.Time { return baseTime.Add(time.Hour) }}
	base.h = testHandler(t, d)
	return &acctEnv{apiEnv: base, d: d}
}

// acctHook stores a hook event of session key whose transcript is in the config folder.
func acctHook(t *testing.T, s *store.Store, key, folder string, at int) {
	t.Helper()
	hookSeq++
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: hookSeq,
		ReceivedAt: baseTime.Add(time.Duration(at) * time.Second),
		Payload:    []byte(`{"transcript_path":"` + folder + `/projects/p/` + key + `.jsonl"}`),
		Event:      core.HarnessEvent{Phase: core.PhasePrompt, SessionKey: key, SourceName: "prompt"}}
	if err := s.SaveHook(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
}

// orgCall stores a call of session key whose response names the organisation org.
func orgCall(t *testing.T, s *store.Store, id, key, org string, at int) {
	t.Helper()
	ex := &core.Exchange{
		RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "cc",
		Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: key,
		Start: baseTime.Add(time.Duration(at) * time.Second),
	}
	if org != "" {
		ex.ResponseHeader = http.Header{"X-Test-Org": {org}}
	}
	ex.End = ex.Start.Add(time.Second)
	if err := s.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
}

// seed stores one session of each kind of account; "hk" has hooks only.
//
//	p1 personal, w1 and w2 work (two folders), o1 an unnamed folder, u1 no hook.
func (e *acctEnv) seedAccounts() {
	t := e.t
	for i, s := range []struct{ key, folder, org string }{
		{"p1", "/home/u/.agent-personal", "aaa"},
		{"w1", "/home/u/.agent", "bbb"},
		{"w2", "/srv/work2", ""},
		{"o1", "/home/u/other", ""},
		{"u1", "", "ccc"},
	} {
		orgCall(t, e.s, "r-"+s.key, s.key, s.org, 10*(i+1))
		if s.folder != "" {
			acctHook(t, e.s, s.key, s.folder, 10*(i+1)+1)
		}
	}
	acctHook(t, e.s, "hk", "/home/u/.agent", 90)
}

func acctID(key string) string {
	return sessionID(store.SessionRow{PrincipalID: core.PrincipalLocal, Client: "cc", SessionKey: key})
}

func (e *apiEnv) body(path string) map[string]any {
	e.t.Helper()
	rec := e.get(path)
	if rec.Code != 200 {
		e.t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

func viewAccount(v map[string]any) map[string]any {
	a, _ := v["overview"].(map[string]any)["account"].(map[string]any)
	return a
}

func account(label, name, folder, full string, orgs ...any) map[string]any {
	m := map[string]any{"label": label, "orgs": append([]any{}, orgs...)}
	for k, v := range map[string]string{"name": name, "folder": folder, "folder_full": full} {
		if v != "" {
			m[k] = v
		}
	}
	return m
}

func rowAccounts(p sessPage) map[string]any {
	out := map[string]any{}
	for _, it := range p.Items {
		l, _ := it["list"].(map[string]any)
		out[it["session_key"].(string)] = l["account"]
	}
	return out
}

func wantAccounts() map[string]any {
	return map[string]any{
		"p1": account("personal", "personal", "~/.agent-personal", "/home/u/.agent-personal", "org aaa"),
		"w1": account("work", "work", "~/.agent", "/home/u/.agent", "org bbb"),
		"w2": account("work", "work", "/srv/work2", "/srv/work2"),
		"o1": account("~/other", "", "~/other", "/home/u/other"),
		"u1": account("unknown", "", "", "", "org ccc"),
		"hk": account("work", "work", "~/.agent", "/home/u/.agent"),
	}
}

// AC1-AC5, AC7, E5: the view, the list's rows and the JSON export carry the same account,
// and the Markdown export names it.
func TestAccounts_ViewListAndExport(t *testing.T) {
	e := newAcctEnv(t, accountNames, nil)
	e.seedAccounts()
	rows := rowAccounts(e.sess(""))
	for key, want := range wantAccounts() {
		if !reflect.DeepEqual(rows[key], want) {
			t.Errorf("row %s account = %v, want %v", key, rows[key], want)
		}
		id := acctID(key)
		if got := viewAccount(e.body("/api/sessions/" + id + "/view")); !reflect.DeepEqual(any(got), want) {
			t.Errorf("view %s account = %v, want %v", key, got, want)
		}
		doc := e.body("/api/sessions/" + id + "/export?format=json")
		session, _ := doc["session"].(map[string]any)
		if got := viewAccount(session); !reflect.DeepEqual(any(got), want) {
			t.Errorf("export %s account = %v, want %v", key, got, want)
		}
	}
	md := e.get("/api/sessions/" + acctID("p1") + "/export").Body.String()
	if want := "- Account: `personal`, `~/.agent-personal`, `org aaa`\n"; !strings.Contains(md, want) {
		t.Errorf("markdown has no %q:\n%s", want, md)
	}
	md = e.get("/api/sessions/" + acctID("u1") + "/export").Body.String()
	if want := "- Account: `unknown`, `org ccc`\n"; !strings.Contains(md, want) {
		t.Errorf("markdown has no %q:\n%s", want, md)
	}
}

// AC4, E4: a session whose calls name two organisations shows both, each once, in the order
// of the calls, in the view and in the list.
func TestAccounts_TwoOrganisations(t *testing.T) {
	e := newAcctEnv(t, nil, nil)
	orgCall(t, e.s, "late", "k", "aaa", 30)
	orgCall(t, e.s, "first", "k", "bbb", 10)
	orgCall(t, e.s, "again", "k", "bbb", 40)
	orgCall(t, e.s, "none", "k", "", 20)
	want := account("unknown", "", "", "", "org bbb", "org aaa")
	if got := rowAccounts(e.sess(""))["k"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("row account = %v, want %v", got, want)
	}
	if got := viewAccount(e.body("/api/sessions/" + acctID("k") + "/view")); !reflect.DeepEqual(got, want) {
		t.Errorf("view account = %v, want %v", got, want)
	}
}

// AC6, AC7, E3, E6: ?account= takes a label or a folder in either form, "unknown" included,
// and combines with the kind and the search text.
func TestAccounts_Filter(t *testing.T) {
	e := newAcctEnv(t, accountNames, nil)
	e.seedAccounts()
	e.sess("") // the rows' facts are built
	for _, tc := range []struct {
		query string
		want  []string // newest first
	}{
		{"?account=work", []string{"hk", "w2", "w1"}},
		{"?account=personal", []string{"p1"}},
		{"?account=~/.agent", []string{"hk", "w1"}},
		{"?account=/home/u/.agent", []string{"hk", "w1"}},
		{"?account=/srv/work2", []string{"w2"}},
		{"?account=~/other", []string{"o1"}},
		{"?account=/home/u/other", []string{"o1"}},
		{"?account=unknown", []string{"u1"}},
		{"?account=nobody", []string{}},
		{"?account=" + strings.Repeat("a", 4096), []string{}},
		{"?account=work&kind=hooks", []string{"hk"}},
		{"?account=personal&kind=hooks", []string{}},
		{"?account=work&kind=all", []string{"hk", "w2", "w1"}},
		{"?account=work&q=w2", []string{"w2"}},
		{"?account=personal&q=w2", []string{}},
		{"?account=work&kind=hooks&q=hk", []string{"hk"}},
		{"?account=%20work%20", []string{"hk", "w2", "w1"}},
	} {
		p := e.sess(tc.query)
		if !slices.Equal(p.keys(), tc.want) || p.Total != 6 {
			t.Errorf("%.60s = %v (total %d), want %v", tc.query, p.keys(), p.Total, tc.want)
		}
	}
	// the filter holds across pages
	if keys, _ := e.walk("?account=work&limit=1"); !slices.Equal(keys, []string{"hk", "w2", "w1"}) {
		t.Errorf("walk = %v", keys)
	}
	// an empty account is no filter, so an offset is allowed
	if p := e.sess("?account=&offset=0"); len(p.Items) != 6 {
		t.Errorf("empty account = %v", p.keys())
	}
	for _, q := range []string{"?account=work&offset=0", "?account=" + strings.Repeat("a", 4097)} {
		wantEnvelope(t, e.get("/api/sessions"+q), 400, "bad_request")
	}
}

// AC7: `accounts` lists the named accounts and the folders of the sessions read, each once,
// sorted, with "unknown" last.
func TestAccounts_ListOfKnown(t *testing.T) {
	names := map[string]string{"~/.agent": "work", "/srv/work2": "work", "/never/seen": "zeta"}
	e := newAcctEnv(t, names, nil)
	e.seedAccounts()
	e.sess("")
	want := []any{"work", "zeta", "~/.agent-personal", "~/other", "unknown"}
	slices.SortFunc(want[:4], func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
	for _, q := range []string{"", "?account=nobody"} {
		if got := e.body("/api/sessions" + q)["accounts"]; !reflect.DeepEqual(got, any(want)) {
			t.Errorf("%q accounts = %v, want %v", q, got, want)
		}
	}
}

// AC7: with no session and no name the list is empty, not null, and has no "unknown".
func TestAccounts_ListEmpty(t *testing.T) {
	e := newAcctEnv(t, nil, nil)
	if got := e.body("/api/sessions")["accounts"]; !reflect.DeepEqual(got, any([]any{})) {
		t.Errorf("accounts = %#v, want []", got)
	}
}

// AC6, E2: a row whose facts are not built is counted in checking and shows no account.
func TestAccounts_PendingRows(t *testing.T) {
	cache := newDigestCacheCtx(t.Context(), nil, 64)
	e := newAcctEnv(t, accountNames, cache)
	stub := newBuildStub(t, cache)
	stub.hold(true)
	e.seedAccounts()
	for _, it := range e.sessNow("").Items {
		assertPendingShape(t, it)
	}
	p := e.sessNow("?account=work")
	if len(p.Items) != 0 || p.Checking != 6 {
		t.Errorf("filtered with nothing built = %v, checking %d; want none, 6", p.keys(), p.Checking)
	}
	// the kind still rules rows out with no fact read
	if p := e.sessNow("?account=work&kind=hooks"); p.Checking != 1 {
		t.Errorf("hooks kind checking = %d, want 1", p.Checking)
	}
	stub.hold(false)
	if got := e.sess("?account=work").keys(); !slices.Equal(got, []string{"hk", "w2", "w1"}) {
		t.Errorf("after the builds = %v", got)
	}
}

// AC2: naming a view or a row when it is served does not change what is cached.
func TestAccounts_ServingDoesNotChangeTheCache(t *testing.T) {
	e := newAcctEnv(t, accountNames, NewDigestCache(t.Context(), nil))
	e.seedAccounts()
	d := e.d
	d.Ctx, d.Views, d.Timelines = t.Context(), NewViewCache(), NewTimelineCache(t.Context(), nil)
	waitBackground(t, d)
	e.h = Handler(d)
	path := "/api/sessions/" + acctID("w1") + "/view"
	e.sess("")
	if got := viewAccount(e.body(path))["label"]; got != "work" {
		t.Fatalf("label = %v", got)
	}
	d.Accounts = nil
	e.h = Handler(d) // the same caches, no names
	want := account("~/.agent", "", "~/.agent", "/home/u/.agent", "org bbb")
	if got := viewAccount(e.body(path)); !reflect.DeepEqual(got, want) {
		t.Errorf("cached view account = %v, want %v", got, want)
	}
	if got := rowAccounts(e.sess(""))["w1"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("cached row account = %v, want %v", got, want)
	}
}

// AC8: after a restart with another name, old sessions show it, served from the disk cache
// with nothing built again.
func TestAccounts_RenameNeedsNoRebuild(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	e := newDiskEnv(t)
	use := func(name string) {
		e.dep.Rules = map[string]ClientRules{"cc": acctRules{}}
		e.dep.Accounts = map[string]string{"~/.agent": name}
		e.srv = Handler(e.dep)
	}
	use("before")
	e.seed()
	acctHook(t, e.s, "k", "/home/u/.agent", 5)
	viewPath := "/api/sessions/" + sid() + "/view"
	list := e.mustGetReady("/api/sessions")
	view := e.mustGet(viewPath)
	if !strings.Contains(string(list), `"label":"before"`) || !strings.Contains(string(view), `"label":"before"`) {
		t.Fatalf("first run does not show the name:\n%s\n%s", list, view)
	}
	e.flush()

	e.restart("v1")
	use("after")
	builds := countBuilds(t)
	for _, path := range []string{viewPath, "/api/sessions", "/api/sessions?account=after"} {
		got := string(e.mustGet(path))
		if !strings.Contains(got, `"label":"after"`) || strings.Contains(got, "before") {
			t.Errorf("%s after the rename:\n%s", path, got)
		}
	}
	var p struct {
		Accounts []string `json:"accounts"`
	}
	if err := json.Unmarshal(e.mustGet("/api/sessions?account="+url.QueryEscape("~/.agent")), &p); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Accounts, []string{"after", "unknown"}) {
		t.Errorf("accounts = %v, want [after unknown]", p.Accounts)
	}
	if c, b := e.computes(), builds.Load(); c != 0 || b != 0 {
		t.Errorf("computes %d, session builds %d after the rename, want none", c, b)
	}
}
