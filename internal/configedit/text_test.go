package configedit

import (
	"strings"
	"testing"
)

// Anchors, tabs and a non-mapping capture are refused too.
func TestAddCaptureDirRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"anchor":      "base: &b\n  x: 1\ncapture:\n  workers: 1\n",
		"empty":       "capture:\nlog_level: debug\n",
		"list":        "capture:\n  - a\n",
		"quoted key":  "\"capture\": {}\n",
		"inline":      "capture: null\n",
		"two":         "capture:\n  workers: 1\ncapture:\n  workers: 2\n",
		"crlf":        "listen_addr: 127.0.0.1:1\r\n",
		"tab":         "capture:\n\tworkers: 1\n",
		"doc marker":  "---\nlisten_addr: 127.0.0.1:1\n",
		"anchor tag":  "capture: &c\n  workers: 1\n",
		"alias value": "a: *x\n",
	} {
		if out, why := AddCaptureDir(text, "/d"); why == "" {
			t.Errorf("%s: edited to %q", name, out)
		}
	}
}

// AC12: the key alone changes. Every other line, the comment beside it, the line endings and
// the end of the file stay; a last line with no ending gets one (D26).
func TestSetKeepDays(t *testing.T) {
	for name, c := range map[string]struct {
		in   string
		days int
		want string
	}{
		"replace":          {"capture:\n  dir: /d\n  keep_days: 90\nui:\n  enabled: true\n", 30, "capture:\n  dir: /d\n  keep_days: 30\nui:\n  enabled: true\n"},
		"comment beside":   {"capture:\n  keep_days:   90   # a quarter\n", 7, "capture:\n  keep_days:   7   # a quarter\n"},
		"quoted":           {"capture:\n  \"keep_days\": \"90\"\n", 7, "capture:\n  \"keep_days\": 7\n"},
		"no value":         {"capture:\n  keep_days:\n  workers: 1\n", 7, "capture:\n  keep_days: 7\n  workers: 1\n"},
		"forever":          {"capture:\n  dir: /d\n  keep_days: 90 # mine\n", 0, "capture:\n  dir: /d\n  # keep_days: 90 # mine\n"},
		"back again":       {"capture:\n  dir: /d\n  # keep_days: 90 # mine\n", 30, "capture:\n  dir: /d\n  keep_days: 30 # mine\n"},
		"forever already":  {"capture:\n  dir: /d\n", 0, "capture:\n  dir: /d\n"},
		"prose stays":      {"capture:\n  # keep_days: 90 was too long\n  dir: /d\n", 30, "capture:\n  keep_days: 30\n  # keep_days: 90 was too long\n  dir: /d\n"},
		"insert":           {"capture:\n    # small\n    workers: 1\n", 30, "capture:\n    keep_days: 30\n    # small\n    workers: 1\n"},
		"empty block":      {"capture:\n  # keep_days: 30\nlog_level: debug\n", 14, "capture:\n  keep_days: 14\nlog_level: debug\n"},
		"bare block":       {"capture:\nlog_level: debug\n", 14, "capture:\n  keep_days: 14\nlog_level: debug\n"},
		"no final newline": {"capture:\n  keep_days: 90", 30, "capture:\n  keep_days: 30\n"},
		"crlf":             {"a: 1\r\ncapture:\r\n  dir: /d\r\n", 30, "a: 1\r\ncapture:\r\n  keep_days: 30\r\n  dir: /d\r\n"},
		"deeper namesake":  {"capture:\n  secret_alerts:\n    extra_patterns:\n      keep_days: \"9\"\n  workers: 1\n", 30, "capture:\n  keep_days: 30\n  secret_alerts:\n    extra_patterns:\n      keep_days: \"9\"\n  workers: 1\n"},
		"other block":      {"ui:\n  # keep_days: 9\n  enabled: true\ncapture:\n  workers: 1\n", 30, "ui:\n  # keep_days: 9\n  enabled: true\ncapture:\n  keep_days: 30\n  workers: 1\n"},
	} {
		got, why := SetKeepDays(c.in, c.days)
		if why != "" || got != c.want {
			t.Errorf("%s: %q (%s)\nwant %q", name, got, why, c.want)
			continue
		}
		if err := onlyKeepDays([]byte(c.in), []byte(got), c.days); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// No capture: at all: a block is appended, and every line that is there stays, blank ones too.
func TestSetKeepDaysAppends(t *testing.T) {
	for _, in := range []string{"", "a: 1\n", "a: 1", "a: 1\n\n\n", "a: 1\r\n"} {
		got, why := SetKeepDays(in, 30)
		if why != "" || !strings.HasPrefix(got, in) {
			t.Errorf("%q: %q (%s)", in, got, why)
		}
		if strings.Contains(in, "\r") != strings.Contains(got, "\r") {
			t.Errorf("%q: line endings changed: %q", in, got)
		}
		if err := onlyKeepDays([]byte(in), []byte(got), 30); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}

// E3: what cannot be edited safely is refused, with a reason.
func TestSetKeepDaysRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"flow":         "capture: {keep_days: 90}\n",
		"two captures": "capture:\n  keep_days: 90\ncapture:\n  workers: 2\n",
		"two keys":     "capture:\n  keep_days: 90\n  keep_days: 80\n",
		"anchor":       "capture: &c\n  keep_days: 90\n",
		"merge":        "capture:\n  <<: *base\n",
		"tab":          "capture:\n\tkeep_days: 90\n",
		"documents":    "---\ncapture:\n  keep_days: 90\n",
		"mixed ends":   "a: 1\r\ncapture:\n  keep_days: 90\n",
		"block scalar": "capture:\n  keep_days: |\n    90\n",
		"list":         "capture:\n  - keep_days\n",
	} {
		if out, why := SetKeepDays(text, 30); why == "" {
			t.Errorf("%s: edited to %q", name, out)
		}
	}
}
