package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/launch"
)

// LaunchCommand is the gateway command the shell function runs to get the settings file of
// one launch (spec 065).
const LaunchCommand = "launch-settings"

// gitAuthMethod is git's variable for how it logs in to a proxy. Without it git sends no
// user name until the proxy asks for one, which this proxy never does (065 research).
const gitAuthMethod = "GIT_HTTP_PROXY_AUTHMETHOD"

// TagSettings is the settings document doc made for the launch id: the id is the user name
// in the gateway's proxy URLs, git is told to send it, and the gateway's hooks carry it in a
// header. Everything else stays as it is, the user's own keys included. ok is false when doc
// sends no traffic through a proxy on this machine, so there is nothing to tag.
func TagSettings(doc []byte, id string) (out []byte, ok bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber() // a number of the user's stays as it is written
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, false, errors.New("the settings file is not a JSON object")
	}
	env, _ := m["env"].(map[string]any)
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY"} {
		s, _ := env[k].(string)
		if tagged := tagProxy(s, id); tagged != "" {
			env[k], ok = tagged, true
		}
	}
	if !ok {
		return nil, false, nil
	}
	if _, set := env[gitAuthMethod]; !set {
		env[gitAuthMethod] = "basic"
	}
	hooks, _ := m["hooks"].(map[string]any)
	for _, entries := range hooks {
		list, _ := entries.([]any)
		for _, e := range list {
			entry, _ := e.(map[string]any)
			hs, _ := entry["hooks"].([]any)
			for _, h := range hs {
				if isGatewayHook(h) {
					tagHook(h.(map[string]any), id)
				}
			}
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, false, err
	}
	return b.Bytes(), true, nil
}

// tagProxy is the proxy URL s with id as its user name, or "" when s is not one to tag: not
// on this machine, or with a user name of its own. git sends no user name without a
// password, so there is one; it means nothing.
func tagProxy(s, id string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	u.User = url.UserPassword(id, "x")
	return u.String()
}

// tagHook adds the launch id to an http hook's headers.
func tagHook(h map[string]any, id string) {
	headers, _ := h["headers"].(map[string]any)
	if headers == nil {
		headers = map[string]any{}
	}
	headers[launch.Header] = id
	h["headers"] = headers
}

// TagsLaunches says whether the text of a `claude` function, installed or written by hand,
// asks the gateway for each launch's settings.
func TagsLaunches(fn string) bool { return strings.Contains(fn, " "+LaunchCommand+" ") }
