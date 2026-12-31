package claudecode

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const userHook = `{"type":"command","command":"my-notify.sh app-hook"}`

func add(t *testing.T, old []byte, exists bool, line string, made json.RawMessage) ([]byte, json.RawMessage) {
	t.Helper()
	out, rec, err := AddAppHooks(old, exists, line, made)
	if err != nil {
		t.Fatalf("add: %v\n%q", err, old)
	}
	if why := CheckAppHooks(out, line); why != "" {
		t.Fatalf("after add: %s\n%s", why, out)
	}
	return out, rec
}

func remove(t *testing.T, data []byte, made json.RawMessage) ([]byte, bool) {
	t.Helper()
	out, gone, err := RemoveAppHooks(data, made)
	if err != nil {
		t.Fatalf("remove: %v\n%q", err, data)
	}
	return out, gone
}

// roundTrip is the property: install then uninstall gives the original bytes, and install
// twice gives the same as once.
func roundTrip(t *testing.T, old []byte) []byte {
	t.Helper()
	once, rec := add(t, old, true, hookLine, nil)
	twice, rec2 := add(t, once, true, hookLine, rec)
	if !bytes.Equal(once, twice) {
		t.Fatalf("install twice differs:\n%q\n%q", once, twice)
	}
	back, gone := remove(t, twice, rec2)
	if gone || !bytes.Equal(back, old) {
		t.Fatalf("uninstall did not give the original (gone=%v):\nold  %q\nwith %q\nback %q", gone, old, once, back)
	}
	// an entry of ours at another path or address is replaced by one new entry
	moved, rec3 := add(t, old, true, otherLine, nil)
	now, rec3 := add(t, moved, true, hookLine, rec3)
	if bytes.Contains(now, []byte("/opt/old")) || !bytes.Equal(now, once) {
		t.Fatalf("replaced differs from a fresh install:\n%q\n%q", now, once)
	}
	if back, _ := remove(t, now, rec3); !bytes.Equal(back, old) {
		t.Fatalf("uninstall after a replace:\n%q\n%q", old, back)
	}
	return once
}

var shapes = []string{
	`{}`,
	"{}\n",
	"{ }",
	"{\n}\n",
	"{\n\n  }",
	"",
	"\n",
	"  \r\n ",
	`{"model":"opus"}`,
	`{"a":1,"b":[1,2,{"c":"}]"}]}`,
	"{\n  \"model\": \"opus\",\n  \"env\": {\"API_KEY\": \"sk-secret\"}\n}\n",
	"{\r\n  \"model\": \"opus\"\r\n}\r\n",
	"\xef\xbb\xbf{\n\t\"model\": \"opus\"\n}",
	"\xef\xbb\xbf",
	"{\n    \"big\": 12345678901234567890123,\n    \"f\":1.50e+400,\n    \"s\"  :  \"a   b\\u0041\"\n}\n",
	`{"hooks":{}}`,
	"{\n  \"hooks\": {},\n  \"model\": \"x\"\n}\n",
	"{\n  \"hooks\": {\n  }\n}\n",
	`{"hooks":{"Stop":[]}}`,
	"{\n  \"hooks\": {\n    \"Stop\": [ ],\n    \"PreToolUse\": [\n    ]\n  }\n}\n",
	"{\n  \"hooks\": {\n    \"Stop\": [\n      {\n        \"hooks\": [\n          " + userHook + "\n        ]\n      }\n    ]\n  }\n}\n",
	`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[` + userHook + `]}],"MyOwn":[1]}}`,
	"{\n  \"hooks\": {\"Stop\": [{\"hooks\": []}], \"Other\": []}\n}",
	"{\"a\": {\"hooks\": {\"Stop\": 3}}}",
}

func TestAppHooksRoundTrip(t *testing.T) {
	for i, s := range shapes {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			once := roundTrip(t, []byte(s))
			if strings.Contains(s, "secret") && !bytes.Contains(once, []byte("sk-secret")) {
				t.Fatal("a user value went")
			}
		})
	}
}

// The same property over random layouts of random documents.
func TestAppHooksRoundTripRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	space := func() string {
		return []string{"", "", " ", "  ", "\n", "\n  ", "\n\t\t", "\r\n    ", " \n \n "}[r.IntN(9)]
	}
	var value func(depth int, v any) string
	value = func(depth int, v any) string {
		var parts []string
		switch t := v.(type) {
		case jobj:
			for _, m := range t {
				parts = append(parts, space()+quoteJSON(m.key)+space()+":"+space()+value(depth+1, m.val)+space())
			}
			if len(parts) == 0 {
				return "{" + space() + "}"
			}
			return "{" + strings.Join(parts, ",") + "}"
		case []any:
			for _, x := range t {
				parts = append(parts, space()+value(depth+1, x)+space())
			}
			if len(parts) == 0 {
				return "[" + space() + "]"
			}
			return "[" + strings.Join(parts, ",") + "]"
		default:
			out, _ := json.Marshal(t)
			return string(out)
		}
	}
	user := jobj{{"type", "command"}, {"command", "say done; echo gateway app-hook"}}
	group := jobj{{"matcher", "Bash"}, {"hooks", []any{user}}}
	for range 300 {
		var doc jobj
		if r.IntN(2) == 0 {
			doc = append(doc, jmember{"env", jobj{{"K", "v"}}})
		}
		if r.IntN(3) > 0 {
			var h jobj
			for _, ev := range []string{"Stop", "PreToolUse", "Mine"} {
				switch r.IntN(4) {
				case 0:
					h = append(h, jmember{ev, []any{}})
				case 1:
					h = append(h, jmember{ev, []any{group}})
				case 2:
					h = append(h, jmember{ev, []any{group, group}})
				}
			}
			doc = append(doc, jmember{"hooks", h})
		}
		if r.IntN(2) == 0 {
			doc = append(doc, jmember{"model", "m"})
		}
		s := space() + value(0, doc) + space()
		if !json.Valid([]byte(s)) {
			t.Fatalf("bad test document %q", s)
		}
		roundTrip(t, []byte(s))
	}
}

func FuzzAppHooks(f *testing.F) {
	for _, s := range shapes {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, old []byte) {
		out, rec, err := AddAppHooks(old, true, hookLine, nil)
		if err != nil || HasAppHooks(old) {
			return
		}
		if !json.Valid(bytes.TrimPrefix(out, bom)) {
			t.Fatalf("add broke the file: %q -> %q", old, out)
		}
		back, _, err := RemoveAppHooks(out, rec)
		if err != nil || !bytes.Equal(back, old) {
			t.Fatalf("not the original: %q -> %q -> %q (%v)", old, out, back, err)
		}
	})
}

func TestAppHooksMissingFile(t *testing.T) {
	out, rec := add(t, nil, false, hookLine, nil)
	again, rec := add(t, out, true, hookLine, rec)
	if !bytes.Equal(out, again) {
		t.Fatal("install twice differs")
	}
	if _, gone := remove(t, out, rec); !gone {
		t.Fatal("the made file is not to be deleted")
	}
	// with something of the user's added since, the file stays
	edited := bytes.Replace(out, []byte("{\n  \"hooks\""), []byte("{\n  \"model\": \"x\",\n  \"hooks\""), 1)
	back, gone := remove(t, edited, rec)
	if gone || string(back) != "{\n  \"model\": \"x\"\n}\n" {
		t.Fatalf("gone=%v %q", gone, back)
	}
}

// A user's entry before or after ours stays, and so does an edit elsewhere between install
// and uninstall.
func TestAppHooksUserEditsStay(t *testing.T) {
	old := "{\n  \"model\": \"a\",\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\": [" + userHook + "]}\n    ]\n  }\n}\n"
	with, rec := add(t, []byte(old), true, hookLine, nil)

	edited := strings.Replace(string(with), `"a"`, `"b"`, 1)
	after := strings.Replace(edited, "\n    ],\n    \"", ",\n      {\"hooks\": [{\"type\":\"command\",\"command\":\"later\"}]}\n    ],\n    \"", 1)
	if after == edited {
		t.Fatalf("no place for the later entry:\n%s", edited)
	}
	back, _ := remove(t, []byte(after), rec)
	for _, want := range []string{`"model": "b"`, userHook, `"later"`} {
		if !strings.Contains(string(back), want) {
			t.Errorf("lost %s:\n%s", want, back)
		}
	}
	if HasAppHooks(back) || !json.Valid(back) {
		t.Fatalf("ours left or broken:\n%s", back)
	}
}

// Our hook in the user's own group, beside their hook, is taken out alone.
func TestAppHooksSharedGroup(t *testing.T) {
	old := []byte(`{"hooks":{"Stop":[{"matcher":"x","hooks":[` + userHook + `,{"type":"command","command":` + quoteJSON(otherLine) + `}]}]}}`)
	out, rec := add(t, old, true, hookLine, nil)
	if bytes.Contains(out, []byte("/opt/old")) || !bytes.Contains(out, []byte(userHook)) {
		t.Fatalf("%s", out)
	}
	back, _ := remove(t, out, rec)
	if string(back) != `{"hooks":{"Stop":[{"matcher":"x","hooks":[`+userHook+`]}]}}` {
		t.Fatalf("%s", back)
	}
}

// With no record (the state file is gone) exactly our entries go; containers stay.
func TestAppHooksRemoveWithoutRecord(t *testing.T) {
	old := []byte("{\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\": [" + userHook + "]}\n    ]\n  }\n}\n")
	out, _ := add(t, old, true, hookLine, nil)
	back, gone := remove(t, out, nil)
	if gone || HasAppHooks(back) || !bytes.Contains(back, []byte(userHook)) || !bytes.Contains(back, []byte(`"SessionEnd": []`)) {
		t.Fatalf("%s", back)
	}
}

func TestAppHooksRefused(t *testing.T) {
	for _, s := range []string{
		`{`, `[]`, `null`, `{} x`, "// c\n{}", `{"a":1,}`,
		`{"hooks":[]}`, `{"hooks":null}`, `{"hooks":{"Stop":{}}}`, `{"hooks":{"Other":1}}`,
		`{"a":1,"a":2}`, `{"hooks":{},"hooks":{}}`, `{"hooks":{"Stop":[],"St\u006fp":[]}}`,
	} {
		if out, _, err := AddAppHooks([]byte(s), true, hookLine, nil); err == nil {
			t.Errorf("%q was edited: %q", s, out)
		}
	}
}

func TestAppHooksContent(t *testing.T) {
	out, _ := add(t, nil, false, hookLine, nil)
	var doc struct {
		Hooks map[string][]struct {
			Matcher *string
			Hooks   []map[string]any
		}
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Hooks) != len(phases) {
		t.Fatalf("%d events, want %d", len(doc.Hooks), len(phases))
	}
	for ev, g := range doc.Hooks {
		h := g[0].Hooks[0]
		if _, async := h["async"]; async || len(g) != 1 || g[0].Matcher != nil || h["type"] != "command" || h["command"] != hookLine || h["timeout"] != 5.0 {
			t.Fatalf("%s: %+v", ev, g)
		}
	}
	if !slices.Equal(AppHooksView(out), out) {
		t.Fatalf("view of an all-ours file:\n%s", AppHooksView(out))
	}
	if v := AppHooksView([]byte(`{"env":{"K":"sk-secret"},"hooks":{"Stop":[{"hooks":[` + userHook + `]}]}}`)); v == nil || len(v) != 0 {
		t.Fatalf("view shows the user's: %q", v)
	}
}

// The user replaced the file install made: a record of the old one takes nothing from it.
func TestAppHooksOldRecordOfAnotherFile(t *testing.T) {
	_, rec := add(t, nil, false, hookLine, nil)
	for _, own := range []string{"{}", `{"hooks":{"Stop":[]}}`} {
		if back, gone, err := RemoveAppHooks([]byte(own), rec); err != nil || gone || string(back) != own {
			t.Errorf("without ours: %q, gone %v, %v", back, gone, err)
		}
		with, now := add(t, []byte(own), true, hookLine, rec)
		if back, gone, err := RemoveAppHooks(with, now); err != nil || gone || string(back) != own {
			t.Errorf("round trip of %s: %q, gone %v, %v", own, back, gone, err)
		}
	}
}
