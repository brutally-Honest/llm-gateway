package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// The app's hooks in the user's own settings file (spec 076). Install owns only the entries
// whose command is a gateway's app-hook; the file is edited as text (jsontext.go).

// appHookTimeout is the hook's own limit in seconds. app-hook gives up after one.
const appHookTimeout = 5

// AppMade is what install made in the file besides its entries, so uninstall can take that
// away again. It holds no value of the user's, only names and white space.
type AppMade struct {
	Created bool     `json:"created,omitempty"` // the file
	Blank   *string  `json:"blank,omitempty"`   // what a file with no JSON in it held
	Hooks   bool     `json:"hooks,omitempty"`   // the hooks object
	Events  []string `json:"events,omitempty"`  // these events' lists
	// Inner is the white space each empty object or list held before install filled it, by
	// its path: "" is the root.
	Inner map[string]string `json:"inner,omitempty"`
}

func (m AppMade) encode() json.RawMessage {
	out, _ := json.Marshal(m)
	return out
}

func decodeMade(raw json.RawMessage) AppMade {
	var m AppMade
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m) // a broken record only means less is taken away
	}
	return m
}

func (m *AppMade) keep(path string, was *string) {
	if was == nil {
		return
	}
	if m.Inner == nil {
		m.Inner = map[string]string{}
	}
	m.Inner[path] = *was
}

// appEvents are the events the app's hooks are set for: every one the gateway reads.
func appEvents() []string { return slices.Sorted(maps.Keys(phases)) }

// appHook is one hook entry. It is not async, unlike the terminal's http hooks: Claude Code
// waits for it, so PreToolUse has arrived before the tool runs and PostToolUse comes after it.
// The file checkpoints depend on that order (internal/effects, OnStored).
func appHook(command string) jobj {
	return jobj{{"type", "command"}, {"command", command}, {"timeout", appHookTimeout}}
}

// appGroup is one element of an event's list. It has no matcher, as in HookSnippet.
func appGroup(command string) jobj { return jobj{{"hooks", []any{appHook(command)}}} }

// settingsText is a parsed file: hooks is nil when the file has none.
type settingsText struct {
	root, hooks *jnode
}

// readSettings parses b and checks that hooks, when there, is an object of lists.
func readSettings(b []byte) (settingsText, error) {
	root, err := parseSettings(b)
	if err != nil {
		return settingsText{}, err
	}
	_, hooks := root.member("hooks")
	if hooks == nil {
		return settingsText{root: root}, nil
	}
	if hooks.kind != '{' {
		return settingsText{}, errors.New("hooks is not an object")
	}
	for _, it := range hooks.items {
		if it.val.kind != '[' {
			return settingsText{}, fmt.Errorf("hooks.%s is not a list", it.key)
		}
	}
	return settingsText{root: root, hooks: hooks}, nil
}

// ourHook says whether the hook entry at n is one of the gateway's.
func ourHook(b []byte, n *jnode) bool {
	var h struct {
		Type, Command string
		Args          json.RawMessage
	}
	return json.Unmarshal(b[n.start:n.end], &h) == nil && h.Type == "command" && h.Args == nil && isAppHookLine(h.Command)
}

// ourHooks are the places, in a group's hooks list, of the gateway's entries. list is nil
// when the group has no such list.
func ourHooks(b []byte, group *jnode) (list *jnode, ours []int) {
	if group.kind != '{' {
		return nil, nil
	}
	_, list = group.member("hooks")
	if list == nil || list.kind != '[' {
		return nil, nil
	}
	for i, it := range list.items {
		if ourHook(b, it.val) {
			ours = append(ours, i)
		}
	}
	return list, ours
}

func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// satisfies says whether a group already does the work of appGroup: it holds the wanted entry
// and no matcher narrows it.
func satisfies(b []byte, group *jnode, command string) bool {
	list, ours := ourHooks(b, group)
	if len(ours) != 1 {
		return false
	}
	var g struct{ Matcher string }
	if json.Unmarshal(b[group.start:group.end], &g) != nil || (g.Matcher != "" && g.Matcher != "*") {
		return false
	}
	h := list.items[ours[0]].val
	want := jstyle{colon: ":"}.render(appHook(command), "", false)
	return sameJSON(b[h.start:h.end], []byte(want))
}

// dropOne takes out the first entry of the gateway's that keep does not name, or ok false.
// keep is the group, by event, that stays as it is.
func dropOne(b []byte, t settingsText, made AppMade, keep map[string]int) ([]byte, bool) {
	if t.hooks == nil {
		return b, false
	}
	for _, ev := range t.hooks.items {
		for i, group := range ev.val.items {
			if k, ok := keep[ev.key]; ok && k == i {
				continue
			}
			list, ours := ourHooks(b, group.val)
			switch {
			case len(ours) == 0:
				continue
			case len(ours) == len(list.items): // nothing of the user's: the whole group goes
				return removeItem(b, ev.val, i, made.Inner["hooks."+ev.key]), true
			}
			return removeItem(b, list, ours[0], ""), true
		}
	}
	return b, false
}

// AddAppHooks puts the gateway's app hooks, running command, into old, the user's settings
// file (exists false: there is none). made is what an earlier install recorded, and the new
// record is returned. When the entries are already there, out is old. An error means the file
// cannot be edited safely and nothing is changed.
func AddAppHooks(old []byte, exists bool, command string, made json.RawMessage) (out []byte, record json.RawMessage, err error) {
	m := decodeMade(made)
	if !HasAppHooks(old) {
		m = AppMade{} // nothing of ours is in it, so the record is of a file that is gone
	}
	events := appEvents()
	all := make(jobj, 0, len(events))
	for _, ev := range events {
		all = append(all, jmember{ev, []any{appGroup(command)}})
	}
	if rest := bytes.TrimPrefix(old, bom); !exists || len(bytes.TrimSpace(rest)) == 0 {
		s := jstyle{multi: true, nl: "\n", unit: "  ", colon: ": "}
		if bytes.Contains(old, []byte("\r\n")) {
			s.nl = "\r\n"
		}
		m = AppMade{Hooks: true, Events: events}
		text := s.render(jobj{{"hooks", all}}, "", true) + s.nl
		if !exists {
			m.Created = true
		} else {
			was := string(old)
			m.Blank = &was
			if bytes.HasPrefix(old, bom) {
				text = string(bom) + text
			}
		}
		return []byte(text), m.encode(), nil
	}

	t, err := readSettings(old)
	if err != nil {
		return nil, nil, err
	}
	b := slices.Clone(old)
	s := styleOf(b, t.root)

	// The one group per event that stays or is written over: one that already does the work,
	// else one that holds only entries of ours. Every other entry of ours goes.
	for {
		keep := map[string]int{}
		if t.hooks != nil {
			for _, ev := range t.hooks.items {
				if !slices.Contains(events, ev.key) {
					continue
				}
				for i, group := range ev.val.items {
					if satisfies(b, group.val, command) {
						keep[ev.key] = i
						break
					}
					if list, ours := ourHooks(b, group.val); len(ours) > 0 && len(ours) == len(list.items) {
						if _, has := keep[ev.key]; !has {
							keep[ev.key] = i
						}
					}
				}
			}
		}
		next, dropped := dropOne(b, t, m, keep)
		if !dropped {
			break
		}
		b = next
		if t, err = readSettings(b); err != nil {
			return nil, nil, err
		}
	}
	// lists of events no longer wanted, which install made and left empty
	for _, ev := range m.Events {
		if slices.Contains(events, ev) || t.hooks == nil {
			continue
		}
		if i, list := t.hooks.member(ev); list != nil && len(list.items) == 0 {
			b = removeItem(b, t.hooks, i, m.Inner["hooks"])
			if t, err = readSettings(b); err != nil {
				return nil, nil, err
			}
		}
	}

	if t.hooks == nil {
		key := "hooks"
		var was *string
		b, was = appendItem(b, s, t.root, &key, all)
		m.keep("", was)
		m.Hooks, m.Events = true, events
		return b, m.encode(), nil
	}
	for _, ev := range events {
		_, list := t.hooks.member(ev)
		var was *string
		if list == nil {
			b, was = appendItem(b, s, t.hooks, &ev, []any{appGroup(command)})
			m.keep("hooks", was)
			if !slices.Contains(m.Events, ev) {
				m.Events = append(m.Events, ev)
				slices.Sort(m.Events)
			}
		} else {
			k := slices.IndexFunc(list.items, func(it jitem) bool {
				_, ours := ourHooks(b, it.val)
				return len(ours) > 0
			})
			switch {
			case k < 0:
				b, was = appendItem(b, s, list, nil, appGroup(command))
				m.keep("hooks."+ev, was)
			case !satisfies(b, list.items[k].val, command):
				b = replaceItem(b, s, list, k, appGroup(command))
			default:
				continue
			}
		}
		if t, err = readSettings(b); err != nil {
			return nil, nil, err
		}
	}
	return b, m.encode(), nil
}

// RemoveAppHooks takes the gateway's entries out of data, and what made says install made and
// is now empty. gone says the file was made by install and holds nothing else: delete it.
func RemoveAppHooks(data []byte, made json.RawMessage) (out []byte, gone bool, err error) {
	m := decodeMade(made)
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, bom))) == 0 {
		return data, false, nil
	}
	t, err := readSettings(data)
	if err != nil {
		return nil, false, err
	}
	if !HasAppHooks(data) {
		return data, false, nil // empty lists in it can be the user's own
	}
	b := slices.Clone(data)
	for {
		next, dropped := dropOne(b, t, m, nil)
		if !dropped {
			break
		}
		b = next
		if t, err = readSettings(b); err != nil {
			return nil, false, err
		}
	}
	for _, ev := range m.Events {
		if t.hooks == nil {
			break
		}
		if i, list := t.hooks.member(ev); list != nil && len(list.items) == 0 {
			b = removeItem(b, t.hooks, i, m.Inner["hooks"])
			if t, err = readSettings(b); err != nil {
				return nil, false, err
			}
		}
	}
	if m.Hooks && t.hooks != nil && len(t.hooks.items) == 0 {
		i, _ := t.root.member("hooks")
		b = removeItem(b, t.root, i, m.Inner[""])
		if t, err = readSettings(b); err != nil {
			return nil, false, err
		}
	}
	if len(t.root.items) == 0 {
		switch {
		case m.Blank != nil:
			return []byte(*m.Blank), false, nil
		case m.Created:
			return b, true, nil
		}
	}
	return b, false, nil
}

// HasAppHooks says whether data holds an entry of the gateway's.
func HasAppHooks(data []byte) bool {
	v := AppHooksView(data)
	return len(v) > 0
}

// AppHooksView is only the gateway's entries of a settings file, safe to print: nothing of the
// user's is in it. It is empty when there is none, and nil when the file cannot be read.
func AppHooksView(data []byte) []byte {
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, bom))) == 0 {
		return []byte{}
	}
	t, err := readSettings(data)
	if err != nil {
		return nil
	}
	var events jobj
	if t.hooks != nil {
		for _, ev := range t.hooks.items {
			var groups []any
			for _, group := range ev.val.items {
				list, ours := ourHooks(data, group.val)
				var hooks []any
				for _, i := range ours {
					var h struct {
						Command string
						Timeout json.Number
					}
					n := list.items[i].val
					_ = json.Unmarshal(data[n.start:n.end], &h)
					o := jobj{{"type", "command"}, {"command", h.Command}}
					if h.Timeout != "" {
						o = append(o, jmember{"timeout", h.Timeout})
					}
					hooks = append(hooks, o)
				}
				if len(hooks) > 0 {
					groups = append(groups, jobj{{"hooks", hooks}})
				}
			}
			if len(groups) > 0 {
				events = append(events, jmember{ev.key, groups})
			}
		}
	}
	if len(events) == 0 {
		return []byte{}
	}
	s := jstyle{nl: "\n", unit: "  ", colon: ": "}
	return []byte(s.render(jobj{{"hooks", events}}, "", true) + "\n")
}

// AppHooksSnippet is what to add by hand when the file cannot be edited.
func AppHooksSnippet(command string) string {
	out, _, _ := AddAppHooks(nil, false, command, nil)
	return string(out)
}

// CheckAppHooks says why data does not hold the app hooks running command, or "".
func CheckAppHooks(data []byte, command string) string {
	var t settingsText
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, bom))) > 0 {
		var err error
		if t, err = readSettings(data); err != nil {
			return err.Error()
		}
	}
	var missing []string
	for _, ev := range appEvents() {
		found := false
		if t.hooks != nil {
			if _, list := t.hooks.member(ev); list != nil {
				found = slices.ContainsFunc(list.items, func(it jitem) bool { return satisfies(data, it.val, command) })
			}
		}
		if !found {
			missing = append(missing, ev)
		}
	}
	if len(missing) > 0 {
		return "no hook for " + strings.Join(missing, ", ")
	}
	if t.hooks != nil {
		for _, ev := range t.hooks.items {
			n := 0
			for _, group := range ev.val.items {
				_, ours := ourHooks(data, group.val)
				n += len(ours)
			}
			if n > 1 || (n == 1 && !slices.Contains(appEvents(), ev.key)) {
				return "there is a hook too many for " + ev.key
			}
		}
	}
	return ""
}

// What install says before it asks, in plain words (spec 076 AC4).
const (
	AppHooksExplain = "Claude Code in the Claude desktop app (the Code tab) does not send its model calls " +
		"through the gateway. To record those sessions, install adds hooks to your Claude settings file " +
		"(~/.claude/settings.json). Each runs a small command, gateway app-hook, which does nothing outside the app. " +
		"Answers and token counts are then read from the session files Claude Code writes itself.\n" +
		"Not recorded: the network connections of app sessions, normal chats, Cowork, SSH, WSL and cloud " +
		"sessions, and sessions from before this."
	AppHooksQuestion = "Also record Claude Code sessions in the Claude desktop app?"
)
