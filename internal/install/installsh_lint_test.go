package install

import (
	"os"
	"testing"
)

// unbracedBeforeNonASCII returns the 1-based line numbers where a $name (ASCII name,
// [A-Za-z_][A-Za-z0-9_]*) is directly followed by a byte >= 0x80. bash 3.2 (macOS
// /bin/sh) in a UTF-8 locale reads the first byte of such a character as part of the
// name, and set -u then stops the script (spec 058 AC1). ${name} is never flagged,
// because the brace follows the $ and no name starts there. $1, $$ and $? are not names.
func unbracedBeforeNonASCII(src []byte) []int {
	var lines []int
	line := 1
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			line++
			continue
		}
		if src[i] != '$' || i+1 >= len(src) || !isNameStart(src[i+1]) {
			continue
		}
		end := i + 2
		for end < len(src) && isNameChar(src[end]) {
			end++
		}
		if end < len(src) && src[end] >= 0x80 {
			lines = append(lines, line)
		}
		i = end - 1
	}
	return lines
}

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isNameChar(c byte) bool {
	return isNameStart(c) || (c >= '0' && c <= '9')
}

// install.sh must not write $name directly before a non-ASCII byte. The scan runs on
// every OS: the bug only shows in a terminal on macOS, which no other test reaches
// (spec 058 AC1).
func TestInstallShNoUnbracedExpansionBeforeNonASCII(t *testing.T) {
	src, err := os.ReadFile(installSh)
	if err != nil {
		t.Fatalf("read install.sh: %v", err)
	}
	for _, n := range unbracedBeforeNonASCII(src) {
		t.Errorf("install.sh:%d: $name is directly followed by a non-ASCII byte; write ${name} (bash 3.2 in a UTF-8 locale reads the byte as part of the name)", n)
	}
}

func TestUnbracedBeforeNonASCII(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []int
	}{
		{"unbraced before box char", `bar="$bar─"`, []int{1}},
		{"braced before box char", `bar="${bar}─"`, nil},
		{"spinner list with no expansion", `for f in ⠋ ⠙`, nil},
		{"non-ASCII after quoted expansion", `printf '┌%s┐' "$bar"`, nil},
		{"unbraced on second line", "a=1\nx=$a─", []int{2}},
		{"positional parameter before box char", `$1─`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := unbracedBeforeNonASCII([]byte(c.src))
			if len(got) != len(c.want) {
				t.Fatalf("unbracedBeforeNonASCII(%q) = %v, want %v", c.src, got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("unbracedBeforeNonASCII(%q) = %v, want %v", c.src, got, c.want)
				}
			}
		})
	}
}
