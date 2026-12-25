package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
)

// MergeSettings puts want, the settings document install writes, into old, the file
// already on disk, and keeps everything of the user's. Install owns only the keys it
// writes: ANTHROPIC_BASE_URL and the env variables in ownedEnv, the hook entries whose URL
// path is HooksPath (at any host and port, so an old address is still its own), those
// hooks' addresses in sandbox.network.allowedDomains, and the sandbox leaves enabled,
// network.httpProxyPort and network.socksProxyPort. Those are
// removed from old and written again from want, so an owned key the new document no longer
// has is gone and a value the user changed is put back. Every other key, at any depth,
// stays. A user hook in the same matcher or event as a gateway hook stays too.
//
// The result is encoded with sorted keys; reordered says old was not already in that
// form, so the caller can say once that its keys were put in a stable order. An old that
// is not a JSON object is an error and nothing is merged.
func MergeSettings(old, want []byte) (merged []byte, reordered bool, err error) {
	oldDoc, err := decodeObject(old)
	if err != nil {
		return nil, false, err
	}
	wantDoc, err := decodeObject(want)
	if err != nil {
		return nil, false, err
	}
	canon, err := encodeSettings(oldDoc)
	if err != nil {
		return nil, false, err
	}
	reordered = !bytes.Equal(old, canon)

	stripOwned(oldDoc)
	overlay(oldDoc, wantDoc, true)
	merged, err = encodeSettings(oldDoc)
	return merged, reordered, err
}

func decodeObject(data []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // a number the user wrote is written back as it was
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("not a JSON object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("trailing data after the JSON object")
	}
	return doc, nil
}

func encodeSettings(doc map[string]any) ([]byte, error) {
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// stripOwned removes from doc what install writes.
func stripOwned(doc map[string]any) {
	hosts := hookHosts(doc) // before the hooks go
	if env, ok := doc["env"].(map[string]any); ok {
		delete(env, "ANTHROPIC_BASE_URL")
		for _, k := range ownedEnv {
			delete(env, k)
		}
	}
	if hooks, ok := doc["hooks"].(map[string]any); ok {
		for ev, v := range hooks {
			entries, ok := v.([]any)
			if !ok {
				continue
			}
			kept := stripGatewayEntries(entries)
			if len(kept) == 0 {
				delete(hooks, ev)
			} else {
				hooks[ev] = kept
			}
		}
		if len(hooks) == 0 {
			delete(doc, "hooks")
		}
	}
	if sb, ok := doc["sandbox"].(map[string]any); ok {
		changed := delOwned(sb, "enabled")
		if nw, ok := sb["network"].(map[string]any); ok {
			c := delOwned(nw, "httpProxyPort")
			c = delOwned(nw, "socksProxyPort") || c
			if l, ok := nw[allowedDomains].([]any); ok {
				rest := slices.DeleteFunc(slices.Clone(l), func(h any) bool { return slices.Contains(hosts, h) })
				if len(rest) < len(l) {
					c, nw[allowedDomains] = true, rest
					if len(rest) == 0 {
						delete(nw, allowedDomains)
					}
				}
			}
			if c && len(nw) == 0 {
				delete(sb, "network")
				changed = true
			}
		}
		if changed && len(sb) == 0 {
			delete(doc, "sandbox")
		}
	}
}

func delOwned(m map[string]any, k string) bool {
	_, ok := m[k]
	delete(m, k)
	return ok
}

// stripGatewayEntries drops the gateway's hooks from an event's matcher entries; an entry
// left with no hook is dropped, one with the user's hooks keeps them.
func stripGatewayEntries(entries []any) []any {
	var kept []any
	for _, e := range entries {
		m, ok := e.(map[string]any)
		hs, isList := m["hooks"].([]any)
		if !ok || !isList {
			kept = append(kept, e)
			continue
		}
		rest := slices.DeleteFunc(slices.Clone(hs), isGatewayHook)
		switch {
		case len(rest) == len(hs):
			kept = append(kept, e)
		case len(rest) > 0:
			m["hooks"] = rest
			kept = append(kept, m)
		}
	}
	return kept
}

// isGatewayHook says the hook posts to the gateway's hooks route, on any host and port.
func isGatewayHook(h any) bool {
	m, _ := h.(map[string]any)
	s, _ := m["url"].(string)
	u, err := url.Parse(s)
	return err == nil && u.Path == HooksPath()
}

// hookHosts are the addresses, host:port, of the gateway's hooks in doc.
func hookHosts(doc map[string]any) []any {
	var out []any
	hooks, _ := doc["hooks"].(map[string]any)
	for _, v := range hooks {
		entries, _ := v.([]any)
		for _, e := range entries {
			m, _ := e.(map[string]any)
			hs, _ := m["hooks"].([]any)
			for _, h := range hs {
				if !isGatewayHook(h) {
					continue
				}
				u, _ := url.Parse(h.(map[string]any)["url"].(string))
				if !slices.Contains(out, any(u.Host)) {
					out = append(out, u.Host)
				}
			}
		}
	}
	return out
}

// overlay merges src into dst: objects recursively, any other value replaces. Under the
// top-level hooks, src's matcher entries are appended after the ones dst keeps, and so are
// its allowed hosts that dst does not have.
func overlay(dst, src map[string]any, top bool) {
	for k, v := range src {
		sm, sok := v.(map[string]any)
		dm, dok := dst[k].(map[string]any)
		switch {
		case top && k == "hooks" && sok && dok:
			for ev, entries := range sm {
				add, _ := entries.([]any)
				have, _ := dm[ev].([]any)
				dm[ev] = append(have, add...)
			}
		case k == allowedDomains:
			add, _ := v.([]any)
			have, _ := dst[k].([]any)
			for _, h := range add {
				if !slices.Contains(have, h) {
					have = append(have, h)
				}
			}
			dst[k] = have
		case sok && dok:
			overlay(dm, sm, false)
		default:
			dst[k] = v
		}
	}
}

// OwnedSettings is the part of a settings document that install owns, encoded as
// MergeSettings does: the owned env variables, the gateway's hooks (each matcher entry
// keeps only its gateway hooks), those hooks' addresses among the sandbox's allowed hosts
// and the owned sandbox leaves. Nothing else is in it, so
// it is safe to print. Invalid JSON gives nil.
func OwnedSettings(doc []byte) []byte {
	src, err := decodeObject(doc)
	if err != nil {
		return nil
	}
	out := map[string]any{}
	if env, ok := src["env"].(map[string]any); ok {
		o := map[string]any{}
		for _, k := range append([]string{"ANTHROPIC_BASE_URL"}, ownedEnv...) {
			if v, ok := env[k]; ok {
				o[k] = v
			}
		}
		if len(o) > 0 {
			out["env"] = o
		}
	}
	if hooks, ok := src["hooks"].(map[string]any); ok {
		o := map[string]any{}
		for ev, v := range hooks {
			entries, _ := v.([]any)
			var kept []any
			for _, e := range entries {
				m, _ := e.(map[string]any)
				hs, _ := m["hooks"].([]any)
				var gw []any
				for _, h := range hs {
					if isGatewayHook(h) {
						gw = append(gw, h)
					}
				}
				if len(gw) > 0 {
					c := map[string]any{}
					for k, val := range m {
						c[k] = val
					}
					c["hooks"] = gw
					kept = append(kept, c)
				}
			}
			if len(kept) > 0 {
				o[ev] = kept
			}
		}
		if len(o) > 0 {
			out["hooks"] = o
		}
	}
	if sb, ok := src["sandbox"].(map[string]any); ok {
		o := map[string]any{}
		if v, ok := sb["enabled"]; ok {
			o["enabled"] = v
		}
		if nw, ok := sb["network"].(map[string]any); ok {
			n := map[string]any{}
			for _, k := range []string{"httpProxyPort", "socksProxyPort"} {
				if v, ok := nw[k]; ok {
					n[k] = v
				}
			}
			hosts := hookHosts(src)
			l, _ := nw[allowedDomains].([]any)
			if own := slices.DeleteFunc(slices.Clone(l), func(h any) bool { return !slices.Contains(hosts, h) }); len(own) > 0 {
				n[allowedDomains] = own
			}
			if len(n) > 0 {
				o["network"] = n
			}
		}
		if len(o) > 0 {
			out["sandbox"] = o
		}
	}
	b, err := encodeSettings(out)
	if err != nil {
		return nil
	}
	return b
}
