package timeline_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/secretscan/secretscantest"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// Secret alerts in the session view (spec 063).

const (
	awsFormat = "AWS access key"
	// entryLimit is what the UI keeps of an entry's text (internal/ui, entryCut).
	entryLimit = 16 << 10
)

// secretClient is viewRules with the two optional readers: what a tool call names and what
// a tool's end hook carries.
type secretClient struct{ viewRules }

func (secretClient) ToolTargets(name string, input []byte) ([]string, string) {
	var in map[string]string
	if json.Unmarshal(input, &in) != nil {
		return nil, ""
	}
	some := func(v ...string) (out []string) {
		for _, s := range v {
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	switch name {
	case "Bash":
		return nil, in["command"]
	case "Read", "Edit", "Write":
		return some(in["file_path"]), ""
	case "Grep":
		return some(in["path"], in["glob"]), ""
	case "Glob":
		return some(in["pattern"], in["path"]), ""
	}
	return nil, ""
}

func (secretClient) ToolOutputOf(payload []byte) (string, bool) {
	var v struct {
		Response string `json:"tool_response"`
	}
	if json.Unmarshal(payload, &v) != nil || v.Response == "" {
		return "", false
	}
	return v.Response, true
}

func (secretClient) RefusedLines(output string) (out []string) {
	for line := range strings.Lines(output) {
		if strings.Contains(line, "not permitted") {
			out = append(out, line)
		}
	}
	return out
}

type secretSummarizer struct{}

func (secretSummarizer) SummarizeTool(name string, input []byte, _ string) core.ToolSummary {
	var in map[string]string
	_ = json.Unmarshal(input, &in)
	s := core.ToolSummary{Kind: core.ToolOther, Added: -1, Removed: -1}
	switch name {
	case "Bash":
		s.Kind = core.ToolCommand
		s.Arg, _, _ = strings.Cut(in["command"], "\n")
	case "Read", "Edit", "Write":
		s.Kind, s.Path = core.ToolFile, in["file_path"]
	case "Grep", "Glob":
		s.Kind, s.Arg, s.Path = core.ToolSearch, in["pattern"], in["path"]
	}
	return s
}

func secretRules(t *testing.T) *secretscan.Rules {
	t.Helper()
	r, err := secretscan.New(secretscan.Options{Home: "/home/u"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// secretSession is a session in the folder /w whose first prompt has been typed.
func secretSession() *fixture {
	f := newFake()
	f.vhook(core.PhasePrompt, "", "", 0.9)
	return &fixture{f: f}
}

// secretBuild builds the view as the UI does, with the entries cut at entryLimit. A nil
// rules looks for nothing; a nil client is a client with no profile.
func secretBuild(t *testing.T, x *fixture, rules timeline.SecretRules, client *secretClient) timeline.View {
	t.Helper()
	f := x.f
	sess := store.SessionRow{PrincipalID: "p", Client: "c", SessionKey: "k"}
	opts := timeline.Options{Cut: entryLimit, Secrets: rules}
	if client != nil {
		opts.Targets = *client
	}
	entries, err := timeline.Build(f, sess, opts)
	if err != nil {
		t.Fatal(err)
	}
	var fr timeline.FactRules
	if client != nil {
		fr = *client
	}
	facts, err := timeline.CallFacts(f, entries, fr, f.events)
	if err != nil {
		t.Fatal(err)
	}
	exs := map[string]store.ExchangeRow{}
	for _, e := range f.exchanges {
		exs[e.RequestID] = e
	}
	in := timeline.ViewInput{
		Session: sess, Entries: entries, Facts: facts, Exchanges: exs, Hooks: f.hooks,
		Effects: x.effects, Labels: x.labels, Home: "/home/u", Secrets: rules,
		Content: func(h string) []byte { return f.contents[h] },
		Version: "v",
	}
	if client != nil {
		in.Rules, in.Summarizer = *client, secretSummarizer{}
	}
	return timeline.BuildView(in)
}

func secretView(t *testing.T, x *fixture) timeline.View {
	t.Helper()
	return secretBuild(t, x, secretRules(t), &secretClient{})
}

func input(kv ...string) string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// ran adds the hooks of tool calls that ran; a result that starts with "!" ended in failure.
func ran(x *fixture, tools [][3]string, results [][2]string) {
	for i, tc := range tools {
		end := core.PhasePostTool
		for _, r := range results {
			if r[0] == tc[0] && strings.HasPrefix(r[1], "!") {
				end = core.PhasePostToolFailed
			}
		}
		x.f.vhook(core.PhasePreTool, tc[0], tc[1], 2.1+float64(i)/100)
		x.f.vhook(end, tc[0], tc[1], 2.5+float64(i)/100)
	}
}

// oneTurn is turn 1 with the given tool calls, run, and in a second call their results.
func oneTurn(x *fixture, tools [][3]string, results [][2]string) {
	ran(x, tools, results)
	asked(x, tools, results)
}

// asked is oneTurn without the tools' hooks.
func asked(x *fixture, tools [][3]string, results [][2]string) {
	x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{"u:go", "a:ok"}, tools: tools})
	x.f.call(vcallSpec{id: "c2", from: 3, to: 4, msgs: []string{"u:go", "a:ok", "a:done"}, results: results})
}

func secretItemsOf(v timeline.View) (out []timeline.LookItem) {
	for _, it := range v.Overview.NeedsLook {
		if it.Kind == timeline.LookSecret {
			out = append(out, it)
		}
	}
	return out
}

func titles(items []timeline.LookItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Title+" | "+it.Sub)
	}
	return out
}

func wantTitles(t *testing.T, v timeline.View, want ...string) {
	t.Helper()
	got := titles(secretItemsOf(v))
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("secret items = %q, want %q", got, want)
	}
}

// noRun fails when text holds any 8 characters in a row of the value's random part.
func noRun(t *testing.T, what, text, random string) {
	t.Helper()
	if len(random) < 8 {
		t.Fatalf("%s: the made-up value is too short to check", what)
	}
	for i := 0; i+8 <= len(random); i++ {
		if strings.Contains(text, random[i:i+8]) {
			t.Errorf("%s holds a part of the value", what)
			return
		}
	}
}

// awsValue is a made-up AWS access key and its random part, after the 4-letter prefix.
func awsValue(seed uint64) (value, random string) {
	value = secretscantest.Value(awsFormat, seed)
	return value, value[4:]
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// AC1: each file and search tool on a secret file gives one warn item with the tool, the
// path and the turn.
func TestViewSecrets_FileAndSearchTools(t *testing.T) {
	cases := []struct{ name, input, path string }{
		{"Read", input("file_path", "/w/.env"), ".env"},
		{"Edit", input("file_path", "/w/sub/.env"), "sub/.env"},
		{"Write", input("file_path", "/home/u/.netrc"), "~/.netrc"},
		{"Grep", input("pattern", "TOKEN", "path", "/w/.env"), ".env"},
		{"Glob", input("pattern", "*.pem"), "*.pem"},
		{"Read", input("file_path", "~/.aws/credentials"), "~/.aws/credentials"},
	}
	for _, c := range cases {
		t.Run(c.name+" "+c.path, func(t *testing.T) {
			x := secretSession()
			oneTurn(x, [][3]string{{"t1", c.name, c.input}}, [][2]string{{"t1", "ok"}})
			v := secretView(t, x)
			items := secretItemsOf(v)
			if len(items) != 1 {
				t.Fatalf("secret items = %q, want one", titles(items))
			}
			it := items[0]
			if it.Kind != "secret_touched" || it.Tone != "warn" || it.Title != c.name+" "+c.path || it.Sub != "turn 1" {
				t.Errorf("item = %+v, want warn %q in turn 1", it, c.name+" "+c.path)
			}
			if it.Target != (timeline.Target{Kind: "tool", ID: "t1", Turn: 1}) {
				t.Errorf("target = %+v, want the tool", it.Target)
			}
			if len(v.Secrets) != 1 || v.Secrets[0].Path != c.path || v.Secrets[0].Kind != timeline.SecretFileTouch {
				t.Errorf("secrets = %+v", v.Secrets)
			}
		})
	}
}

// AC1: a tool whose input is longer than an entry keeps still names its file.
func TestViewSecrets_LargeToolInput(t *testing.T) {
	big := strings.Repeat("A=1\n", entryLimit/4+100)
	for _, c := range []struct{ name, input, want string }{
		{"Write", input("file_path", "/w/.env", "content", big), "Write .env | turn 1"},
		{"Bash", input("command", "cat .env\n"+big), "Bash command names .env | turn 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := secretSession()
			oneTurn(x, [][3]string{{"t1", c.name, c.input}}, [][2]string{{"t1", "ok"}})
			wantTitles(t, secretView(t, x), c.want)
		})
	}
}

// AC2: a file effect on a secret file with no tool item in its turn gives an item.
func TestViewSecrets_EffectWithNoToolItem(t *testing.T) {
	x := secretSession()
	oneTurn(x, [][3]string{{"t1", "Bash", input("command", "make build")}}, [][2]string{{"t1", "ok"}})
	x.effect(store.EffectRow{Kind: "file_change", At: vat(2.5), Path: "/w/.env", Change: "modified"},
		timeline.EffectLabel{Label: "named", Tool: tool("t1", "Bash")})
	x.effect(store.EffectRow{Kind: "file_read", At: vat(2.6), Path: "/w/server.key"},
		timeline.EffectLabel{Label: "named", Tool: tool("t1", "Bash")})
	v := secretView(t, x)
	items := secretItemsOf(v)
	if len(items) != 2 {
		t.Fatalf("secret items = %q, want the change and the read", titles(items))
	}
	got := items[0].Title + ";" + items[1].Title
	if !strings.Contains(got, ".env changed") || !strings.Contains(got, "server.key read") {
		t.Errorf("titles = %q", got)
	}
}

// AC2: an effect covered by a tool item in the same place gives no second item.
func TestViewSecrets_EffectCoveredByTool(t *testing.T) {
	x := secretSession()
	oneTurn(x, [][3]string{{"t1", "Edit", input("file_path", "/w/.env")}}, [][2]string{{"t1", "ok"}})
	x.effect(store.EffectRow{Kind: "file_change", At: vat(2.3), Path: "/w/.env", Change: "modified"},
		timeline.EffectLabel{Label: "named", Tool: tool("t1", "Edit")})
	wantTitles(t, secretView(t, x), "Edit .env | turn 1")
}

// AC2: a change with no tool running gives one secret item and no second outside-change
// item for the same file; another file's outside change stays.
func TestViewSecrets_OutsideChange(t *testing.T) {
	x := secretSession()
	oneTurn(x, nil, nil)
	for _, p := range []string{"/w/.env", "/w/notes.md"} {
		x.effect(store.EffectRow{Kind: "file_change", At: vat(8), Path: p, Change: "modified", WindowFrom: vat(6)},
			timeline.EffectLabel{Label: "outside"})
	}
	v := secretView(t, x)
	if n := len(secretItemsOf(v)); n != 1 {
		t.Fatalf("secret items = %q, want one", titles(secretItemsOf(v)))
	}
	var outside []string
	for _, it := range v.Overview.NeedsLook {
		if it.Kind == timeline.LookOutside {
			outside = append(outside, it.Title)
		}
	}
	if len(outside) != 1 || !strings.Contains(outside[0], "notes.md") {
		t.Errorf("outside-change items = %q, want only notes.md", outside)
	}
}

// AC2: several calls of one tool on one path in one turn give one item with a count.
func TestViewSecrets_SeveralCallsOnePath(t *testing.T) {
	x := secretSession()
	in := input("file_path", "/w/.env")
	oneTurn(x, [][3]string{{"t1", "Read", in}, {"t2", "Read", in}, {"t3", "Read", in}},
		[][2]string{{"t1", "ok"}, {"t2", "ok"}, {"t3", "ok"}})
	v := secretView(t, x)
	wantTitles(t, v, "Read .env | turn 1 · 3 times")
	if len(v.Secrets) != 1 || v.Secrets[0].Count != 3 {
		t.Errorf("secrets = %+v, want one with count 3", v.Secrets)
	}
}

// AC3: a Bash command gives an item with the file and not the command, also when the file
// is on the command's second line.
func TestViewSecrets_BashCommand(t *testing.T) {
	for name, cmd := range map[string]string{
		"first line":  "cat .env | grep zzmarker",
		"second line": "echo zzmarker\ncat .env",
	} {
		t.Run(name, func(t *testing.T) {
			x := secretSession()
			oneTurn(x, [][3]string{{"t1", "Bash", input("command", cmd)}}, [][2]string{{"t1", "ok"}})
			v := secretView(t, x)
			wantTitles(t, v, "Bash command names .env | turn 1")
			if got := jsonOf(t, v.Secrets) + jsonOf(t, secretItemsOf(v)); strings.Contains(got, "zzmarker") {
				t.Errorf("the alert holds the command: %s", got)
			}
		})
	}
}

// AC5: a value in a prompt and in a tool result gives an item with the format and place.
func TestViewSecrets_ValueInPromptAndResult(t *testing.T) {
	inPrompt, _ := awsValue(1)
	inResult, _ := awsValue(2)
	x := secretSession()
	ask := "u:use " + inPrompt + " please"
	x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{ask, "a:ok"},
		tools: [][3]string{{"t1", "Bash", input("command", "env")}}})
	x.f.call(vcallSpec{id: "c2", from: 3, to: 4, msgs: []string{ask, "a:ok", "a:done"},
		results: [][2]string{{"t1", "KEY=" + inResult}}})
	v := secretView(t, x)
	wantTitles(t, v, awsFormat+" in a prompt | turn 1", awsFormat+" in a tool result | turn 1 · Bash")
	for _, s := range v.Secrets {
		if s.Kind != timeline.SecretValue || s.Format != awsFormat || s.Turn != 1 {
			t.Errorf("touch = %+v", s)
		}
	}
}

// AC5: the same value in a model's reply gives no item.
func TestViewSecrets_ValueInReply(t *testing.T) {
	value, _ := awsValue(3)
	x := secretSession()
	x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{"u:go", "a:here: " + value}})
	x.f.call(vcallSpec{id: "c2", from: 3, to: 4, msgs: []string{"u:go", "a:here: " + value, "a:done"}})
	v := secretView(t, x)
	wantTitles(t, v)
	if len(v.Secrets) != 0 {
		t.Errorf("secrets = %+v, want none", v.Secrets)
	}
}

// AC5 (research D10): a sub-agent call's own user text is the model's instruction and is
// not scanned; its tool results are.
func TestViewSecrets_SubAgent(t *testing.T) {
	inAsk, _ := awsValue(4)
	inResult := secretscantest.Value("GitHub token", 5)
	x := secretSession()
	sub := "u:find " + inAsk
	x.f.call(vcallSpec{id: "b1", from: 1, to: 2, msgs: []string{"u:go"},
		tools: [][3]string{{"t4", "Task", input("prompt", "find "+inAsk)}}})
	x.f.vhook(core.PhasePreTool, "t4", "Task", 2.1)
	x.f.call(vcallSpec{id: "s1", from: 2.2, to: 2.4, msgs: []string{sub},
		tools: [][3]string{{"t5", "Bash", input("command", "env")}}})
	x.f.vhook(core.PhasePreTool, "t5", "Bash", 2.5, func(h *store.HookRow) { h.AgentID, h.AgentType = "ag1", "Explore" })
	x.f.vhook(core.PhasePostTool, "t5", "Bash", 2.6, func(h *store.HookRow) { h.AgentID, h.AgentType = "ag1", "Explore" })
	x.f.call(vcallSpec{id: "s2", from: 2.7, to: 2.8, msgs: []string{sub, "a:looked"},
		results: [][2]string{{"t5", "TOKEN=" + inResult}}})
	x.f.vhook(core.PhasePostTool, "t4", "Task", 2.9)
	x.f.call(vcallSpec{id: "b2", from: 3, to: 4, msgs: []string{"u:go", "a:done"}, results: [][2]string{{"t4", "looked"}}})
	v := secretView(t, x)
	wantTitles(t, v, "GitHub token in a tool result | turn 1 · Bash")
}

// AC6: a value whose only copy is past the cut, or only in a hook payload, is alerted on
// and no part of it is anywhere in the view.
func TestViewSecrets_NoPartOfTheValue(t *testing.T) {
	padding := strings.Repeat("line of output\n", entryLimit/15+100)
	for name, build := range map[string]func(x *fixture, value string){
		"past the cut of a result": func(x *fixture, value string) {
			oneTurn(x, [][3]string{{"t1", "Bash", input("command", "env")}}, [][2]string{{"t1", padding + value}})
		},
		"past the cut of a prompt": func(x *fixture, value string) {
			x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{"u:" + padding + value, "a:ok"}})
		},
		"in a hook payload": func(x *fixture, value string) {
			asked(x, [][3]string{{"t1", "Bash", input("command", "env")}}, nil)
			x.f.vhook(core.PhasePreTool, "t1", "Bash", 2.1)
			hash := x.f.put(jsonOf(t, map[string]string{"tool_response": value}))
			x.f.vhook(core.PhasePostTool, "t1", "Bash", 2.2, func(h *store.HookRow) { h.PayloadHash = hash })
		},
	} {
		t.Run(name, func(t *testing.T) {
			value, random := awsValue(6)
			x := secretSession()
			build(x, value)
			v := secretView(t, x)
			if len(secretItemsOf(v)) != 1 || len(v.Secrets) != 1 {
				t.Errorf("secrets = %+v, want one", v.Secrets)
			}
			// a turn's prompt is shown whole, as before this feature (spec 056, Non-goals)
			for i := range v.Turns {
				v.Turns[i].Prompt = ""
			}
			noRun(t, "the view", jsonOf(t, v), random)
		})
	}
}

// AC6: a path that itself holds a value shows as "a secret file", with no full path, and
// neither secrets nor needs_look holds the value, however the file was touched.
func TestViewSecrets_PathHoldingAValue(t *testing.T) {
	value, random := awsValue(7)
	path := "/w/keys/" + value + ".pem"
	cases := map[string]func(x *fixture){
		"read": func(x *fixture) {
			oneTurn(x, [][3]string{{"t1", "Read", input("file_path", path)}}, [][2]string{{"t1", "ok"}})
		},
		"command": func(x *fixture) {
			oneTurn(x, [][3]string{{"t1", "Bash", input("command", "cat "+path)}}, [][2]string{{"t1", "ok"}})
		},
		"change with a tool": func(x *fixture) {
			oneTurn(x, [][3]string{{"t1", "Bash", input("command", "make")}}, [][2]string{{"t1", "ok"}})
			x.effect(store.EffectRow{Kind: "file_change", At: vat(2.5), Path: path, Change: "created"},
				timeline.EffectLabel{Label: "named", Tool: tool("t1", "Bash")})
		},
		"change with no tool running": func(x *fixture) {
			oneTurn(x, nil, nil)
			x.effect(store.EffectRow{Kind: "file_change", At: vat(8), Path: path, Change: "modified", WindowFrom: vat(6)},
				timeline.EffectLabel{Label: "outside"})
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			x := secretSession()
			build(x)
			v := secretView(t, x)
			if len(v.Secrets) != 1 || v.Secrets[0].Path != "a secret file" || v.Secrets[0].FullPath != "" {
				t.Errorf("secrets = %d touches (%q), want one hidden path", len(v.Secrets), titles(secretItemsOf(v)))
			}
			noRun(t, "secrets", jsonOf(t, v.Secrets), random)
			noRun(t, "needs_look", jsonOf(t, v.Overview.NeedsLook), random)
		})
	}
}

// AC8: with no rules the list is empty, [] in JSON, and there is no item.
func TestViewSecrets_Off(t *testing.T) {
	value, _ := awsValue(8)
	x := secretSession()
	ran(x, [][3]string{{"t1", "Read", ""}}, nil)
	x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{"u:" + value, "a:ok"},
		tools: [][3]string{{"t1", "Read", input("file_path", "/w/.env")}}})
	x.f.call(vcallSpec{id: "c2", from: 3, to: 4, msgs: []string{"u:" + value, "a:ok", "a:done"},
		results: [][2]string{{"t1", value}}})
	x.effect(store.EffectRow{Kind: "file_change", At: vat(8), Path: "/w/.env", Change: "modified", WindowFrom: vat(6)},
		timeline.EffectLabel{Label: "outside"})
	v := secretBuild(t, x, nil, &secretClient{})
	wantTitles(t, v)
	if !strings.Contains(jsonOf(t, v), `"secrets":[]`) {
		t.Errorf("secrets = %#v, want [] in JSON", v.Secrets)
	}
}

// AC10, E2: secret items come first, so eleven failed tools cannot push one out.
func TestViewSecrets_FirstAmongManyItems(t *testing.T) {
	x := secretSession()
	var tools [][3]string
	var results [][2]string
	for i := range 11 {
		id := fmt.Sprintf("f%d", i)
		tools = append(tools, [3]string{id, "Bash", input("command", "false "+id)})
		results = append(results, [2]string{id, "!boom"})
	}
	tools = append(tools, [3]string{"s", "Read", input("file_path", "/w/.env")})
	results = append(results, [2]string{"s", "ok"})
	oneTurn(x, tools, results)
	v := secretView(t, x)
	look := v.Overview.NeedsLook
	if len(look) != 8 || look[0].Kind != timeline.LookSecret || v.Overview.MoreLook != 4 {
		t.Errorf("needs look = %q and %d more, want the secret first of 8 and 4 more", titles(look), v.Overview.MoreLook)
	}
	if kinds := v.Overview.LookKinds; len(kinds) == 0 || kinds[0].Kind != timeline.LookSecret {
		t.Errorf("look kinds = %+v, want the secret first", kinds)
	}
}

// AC10: `secrets` lists every touch, also those past the eight items shown.
func TestViewSecrets_AllTouchesListed(t *testing.T) {
	x := secretSession()
	var tools [][3]string
	var results [][2]string
	for i := range 11 {
		id := fmt.Sprintf("s%d", i)
		tools = append(tools, [3]string{id, "Read", input("file_path", fmt.Sprintf("/w/d%d/.env", i))})
		results = append(results, [2]string{id, "ok"})
	}
	oneTurn(x, tools, results)
	v := secretView(t, x)
	if len(v.Secrets) != 11 || len(v.Overview.NeedsLook) != 8 || v.Overview.MoreLook != 3 {
		t.Errorf("secrets %d, shown %d, more %d; want 11, 8, 3",
			len(v.Secrets), len(v.Overview.NeedsLook), v.Overview.MoreLook)
	}
}

func attemptsOf(v timeline.View) (out []timeline.LookItem) {
	for _, it := range v.Overview.NeedsLook {
		if it.Kind == timeline.LookSecretTry {
			out = append(out, it)
		}
	}
	return out
}

// AC13: a call that was denied, blocked by a sandbox or failed is an attempt, an info item
// of its own that is not a secret touched. A value in its output still is one.
func TestViewSecrets_Attempts(t *testing.T) {
	value, _ := awsValue(13)
	inHook := core.HarnessPhase("result only in the hook")
	cases := []struct {
		name, tool, input string
		end               core.HarnessPhase // "" is hooks off
		result            string            // "!" first is a failure, "" is no result
		touched, tried    []string
	}{
		{"denied read", "Read", input("file_path", "/w/.env"), core.PhasePermissionDenied, "!no",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Read"}},
		{"denied edit", "Edit", input("file_path", "/w/.env"), core.PhasePermissionDenied, "",
			nil, []string{"Tried to edit .env (blocked) | turn 1 · Edit"}},
		{"denied command", "Bash", input("command", "cat .env"), core.PhasePermissionDenied, "",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Bash"}},
		{"denied, hooks off", "Read", input("file_path", "/w/.env"), "", "!Reading is not permitted",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Read"}},
		{"sandboxed command", "Bash", input("command", "cat .env"), core.PhasePostToolFailed, "!cat: .env: Operation not permitted",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Bash"}},
		{"sandbox error behind a pipe", "Bash", input("command", "cat .env | head"), core.PhasePostTool, "cat: .env: Operation not permitted",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Bash"}},
		{"sandbox error past the cut", "Bash", input("command", "cat .env | head"), core.PhasePostTool, strings.Repeat("x ", entryLimit) + "\ncat: .env: Operation not permitted",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Bash"}},
		{"sandbox error only in the hook", "Bash", input("command", "cat .env | head"), inHook, "cat: .env: Operation not permitted",
			nil, []string{"Tried to read .env (blocked) | turn 1 · Bash"}},
		{"sandbox error about another file", "Bash", input("command", "cat .env; cat x"), core.PhasePostTool, "A=1\ncat: x: Operation not permitted",
			[]string{"Bash command names .env | turn 1"}, nil},
		{"failed read", "Read", input("file_path", "/w/.env"), core.PhasePostToolFailed, "!no such file",
			nil, []string{"Tried to read .env (failed) | turn 1 · Read"}},
		{"failed command that printed a key", "Bash", input("command", "cat .env; false"), core.PhasePostToolFailed, "!KEY=" + value,
			[]string{awsFormat + " in a tool result | turn 1 · Bash"}, []string{"Tried to read .env (failed) | turn 1 · Bash"}},
		{"blocked command that printed a key", "Bash", input("command", "env; cat .env"), core.PhasePostToolFailed, "!KEY=" + value + "\ncat: .env: Operation not permitted",
			[]string{awsFormat + " in a tool result | turn 1 · Bash"}, []string{"Tried to read .env (blocked) | turn 1 · Bash"}},
		{"no result yet", "Read", input("file_path", "/w/.env"), "", "",
			nil, []string{"Tried to read .env (no result yet) | turn 1 · Read"}},
		{"ran, hooks off", "Read", input("file_path", "/w/.env"), "", "A=1",
			[]string{"Read .env | turn 1"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := secretSession()
			var results [][2]string
			if c.result != "" && c.end != inHook {
				results = [][2]string{{"t1", c.result}}
			}
			asked(x, [][3]string{{"t1", c.tool, c.input}}, results)
			switch c.end {
			case "":
			case inHook:
				hash := x.f.put(jsonOf(t, map[string]string{"tool_response": c.result}))
				x.f.vhook(core.PhasePreTool, "t1", c.tool, 2.1)
				x.f.vhook(core.PhasePostTool, "t1", c.tool, 2.2, func(h *store.HookRow) { h.PayloadHash = hash })
			default:
				x.f.vhook(core.PhasePreTool, "t1", c.tool, 2.1)
				x.f.vhook(c.end, "t1", c.tool, 2.2)
			}
			v := secretView(t, x)
			wantTitles(t, v, c.touched...)
			tried := attemptsOf(v)
			if got := titles(tried); !reflect.DeepEqual(got, append([]string{}, c.tried...)) {
				t.Errorf("attempts = %q, want %q", got, c.tried)
			}
			if len(v.Secrets) != len(c.touched) || len(v.SecretAttempts) != len(c.tried) {
				t.Errorf("secrets = %+v, attempts = %+v; want %d and %d", v.Secrets, v.SecretAttempts, len(c.touched), len(c.tried))
			}
			for _, it := range tried {
				if it.Tone != "info" || it.Target.Kind != "tool" || it.Target.ID != "t1" {
					t.Errorf("attempt item = %+v, want tone info and the tool as target", it)
				}
			}
			for _, k := range v.Overview.LookKinds {
				if k.Kind == timeline.LookSecret && k.Count != len(c.touched) || k.Kind == timeline.LookSecretTry && k.Words != "1 secret attempt" {
					t.Errorf("look kinds = %+v", v.Overview.LookKinds)
				}
			}
		})
	}
}

// AC13: a call that did not go through read nothing, whatever its input said; a change it
// left on the disk happened and counts.
func TestViewSecrets_EffectsOfAnAttempt(t *testing.T) {
	x := secretSession()
	oneTurn(x, [][3]string{{"t1", "Bash", input("command", "cat .env; echo A=1 > .env; false")}}, [][2]string{{"t1", "!no"}})
	x.effect(store.EffectRow{Kind: "file_read", At: vat(2.1), Path: "/w/.env"},
		timeline.EffectLabel{Label: "named", Tool: tool("t1", "Bash")})
	x.effect(store.EffectRow{Kind: "file_change", At: vat(2.3), Path: "/w/.env", Change: "modified"},
		timeline.EffectLabel{Label: "named", Tool: tool("t1", "Bash")})
	v := secretView(t, x)
	if len(v.Secrets) != 1 || v.Secrets[0].What != ".env changed" || len(v.SecretAttempts) != 1 {
		t.Errorf("secrets = %+v, attempts = %+v; want the change and one attempt", v.Secrets, v.SecretAttempts)
	}
}

// AC13: a file read after a blocked try is listed as both.
func TestViewSecrets_TouchedAfterAnAttempt(t *testing.T) {
	x := secretSession()
	in := input("file_path", "/w/.env")
	oneTurn(x, [][3]string{{"t1", "Read", in}, {"t2", "Read", in}, {"t3", "Read", in}},
		[][2]string{{"t1", "!not permitted"}, {"t2", "!not permitted"}, {"t3", "A=1"}})
	v := secretView(t, x)
	wantTitles(t, v, "Read .env | turn 1")
	if got, want := titles(attemptsOf(v)), []string{"Tried to read .env (blocked) | turn 1 · Read · 2 times"}; !reflect.DeepEqual(got, want) {
		t.Errorf("attempts = %q, want %q", got, want)
	}
}

// E3: a tool whose result no captured call carried has its output read from its end hook.
func TestViewSecrets_ResultOnlyInHook(t *testing.T) {
	value, _ := awsValue(9)
	x := secretSession()
	x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{"u:go", "a:ok"},
		tools: [][3]string{{"t1", "Bash", input("command", "env")}}})
	x.f.vhook(core.PhasePreTool, "t1", "Bash", 2.1)
	hash := x.f.put(jsonOf(t, map[string]string{"tool_response": "KEY=" + value}))
	x.f.vhook(core.PhasePostTool, "t1", "Bash", 2.2, func(h *store.HookRow) { h.PayloadHash = hash })
	wantTitles(t, secretView(t, x), awsFormat+" in a tool result | turn 1 · Bash")
}

// E4: a text over the size an entry keeps is scanned whole, before the cut.
func TestViewSecrets_PastTheCut(t *testing.T) {
	value, _ := awsValue(10)
	x := secretSession()
	out := strings.Repeat("x ", entryLimit) + value
	oneTurn(x, [][3]string{{"t1", "Bash", input("command", "env")}}, [][2]string{{"t1", out}})
	wantTitles(t, secretView(t, x), awsFormat+" in a tool result | turn 1 · Bash")
}

// E7 (AC1, AC5): with no profile, values in prompts and tool results are still found; with
// a profile that has no ToolTargeter, a file tool's path is still read.
func TestViewSecrets_NoToolTargeter(t *testing.T) {
	inPrompt, _ := awsValue(11)
	inResult, _ := awsValue(12)
	x := secretSession()
	ran(x, [][3]string{{"t1", "Read", ""}}, nil)
	ask := "u:use " + inPrompt
	x.f.call(vcallSpec{id: "c1", from: 1, to: 2, msgs: []string{ask, "a:ok"},
		tools: [][3]string{{"t1", "Read", input("file_path", "/w/.env")}}})
	x.f.call(vcallSpec{id: "c2", from: 3, to: 4, msgs: []string{ask, "a:ok", "a:done"},
		results: [][2]string{{"t1", inResult}}})

	t.Run("unknown client", func(t *testing.T) {
		v := secretBuild(t, x, secretRules(t), nil)
		wantTitles(t, v, awsFormat+" in a prompt | turn 1", awsFormat+" in a tool result | turn 1 · Read")
	})
	t.Run("rules without ToolTargeter", func(t *testing.T) {
		sess := store.SessionRow{PrincipalID: "p", Client: "c", SessionKey: "k"}
		r := secretRules(t)
		entries, err := timeline.Build(x.f, sess, timeline.Options{Cut: entryLimit, Secrets: r})
		if err != nil {
			t.Fatal(err)
		}
		facts, err := timeline.CallFacts(x.f, entries, viewRules{}, x.f.events)
		if err != nil {
			t.Fatal(err)
		}
		v := timeline.BuildView(timeline.ViewInput{Session: sess, Entries: entries, Facts: facts, Hooks: x.f.hooks,
			Secrets: r, Rules: viewRules{}, Summarizer: secretSummarizer{},
			Content: func(h string) []byte { return x.f.contents[h] }, Version: "v"})
		var files []string
		for _, s := range v.Secrets {
			if s.Kind == timeline.SecretFileTouch {
				files = append(files, s.What)
			}
		}
		if !reflect.DeepEqual(files, []string{"Read .env"}) {
			t.Errorf("file touches = %q, want Read .env", files)
		}
	})
}
