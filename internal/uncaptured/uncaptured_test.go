package uncaptured

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// The path follows the startup-error record's rule (spec 051 D8).
func TestPath(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want string
		ok   bool
	}{
		{map[string]string{"XDG_STATE_HOME": "/x/state", "HOME": "/h"}, "/x/state/llm-gateway/uncaptured-runs", true},
		{map[string]string{"XDG_STATE_HOME": "state", "HOME": "/h"}, "/h/.local/state/llm-gateway/uncaptured-runs", true},
		{map[string]string{"HOME": "/h"}, "/h/.local/state/llm-gateway/uncaptured-runs", true},
		{map[string]string{"HOME": "h"}, "", false},
		{nil, "", false},
	} {
		got, ok := Path(lookup(c.env))
		if got != c.want || ok != c.ok {
			t.Errorf("%v: got %q, %v", c.env, got, ok)
		}
	}
	if _, ok := Path(nil); ok {
		t.Error("nil lookup")
	}
}

func TestCount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "r")
	if n, err := Count(path, time.Time{}); n != 0 || err != nil {
		t.Fatalf("missing: %d %v", n, err)
	}
	body := "100\n200\nnot a time\n\n300\n-5\n12abc\n 250 \n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		since int64
		want  int
	}{{0, 4}, {200, 3}, {201, 2}, {301, 0}} {
		var since time.Time
		if c.since > 0 {
			since = time.Unix(c.since, 0)
		}
		if n, err := Count(path, since); n != c.want || err != nil {
			t.Errorf("since %d: %d %v, want %d", c.since, n, err, c.want)
		}
	}
	if _, err := Count(dir, time.Time{}); err == nil {
		t.Error("a directory counted")
	}
}

// Only the newest 1 MiB is read; the partial first line is dropped.
func TestCountReadsNewestMiB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r")
	line := "1700000000\n"
	n := (maxRead/len(line))*2 + 7
	if err := os.WriteFile(path, []byte(strings.Repeat(line, n)), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Count(path, time.Time{})
	if err != nil || got > maxRead/len(line) || got < maxRead/len(line)-2 {
		t.Fatalf("got %d (%v), want about %d", got, err, maxRead/len(line))
	}
}
