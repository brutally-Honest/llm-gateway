package install

import (
	"fmt"
	"strings"
)

// unifiedDiff is a line diff of a and b in unified format with 3 lines of context, ""
// when they are equal (research D19). The files it compares are small (a shell startup
// file, a unit, a settings file), so the quadratic LCS is fine.
func unifiedDiff(name string, a, b string) string {
	return unifiedDiffShown(name, a, b, nil)
}

// unifiedDiffShown is unifiedDiff with only the context lines shown(ai, bj) allows (nil:
// every one): ai is the line in a, bj in b, both 0-based. A context line not shown ends the
// hunk, so it is never printed; changed lines always are (spec 053 F9).
func unifiedDiffShown(name string, a, b string, shown func(ai, bj int) bool) string {
	if a == b {
		return ""
	}
	x, y := splitLines(a), splitLines(b)
	n, m := len(x), len(y)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	type op struct {
		kind byte // ' ', '-', '+'
		text string
		ai   int // line in a (0-based) for ' ' and '-'
		bj   int // line in b for ' ' and '+'
	}
	var ops []op
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && x[i] == y[j]:
			ops = append(ops, op{' ', x[i], i, j})
			i++
			j++
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', x[i], i, j})
			i++
		default:
			ops = append(ops, op{'+', y[j], i, j})
			j++
		}
	}
	const ctx = 3
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s (new)\n", name, name)
	for k := 0; k < len(ops); {
		if ops[k].kind == ' ' {
			k++
			continue
		}
		visible := func(o op) bool { return shown == nil || shown(o.ai, o.bj) }
		start := k
		for start > 0 && k-start < ctx && ops[start-1].kind == ' ' && visible(ops[start-1]) {
			start--
		}
		end := k
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			run := end
			for run < len(ops) && ops[run].kind == ' ' && visible(ops[run]) {
				run++
			}
			if run < len(ops) && ops[run].kind != ' ' && run-end <= 2*ctx {
				end = run // a short run of context between two changes joins them
				continue
			}
			end = min(run, end+ctx)
			break
		}
		aStart, bStart, aLen, bLen := ops[start].ai, ops[start].bj, 0, 0
		for _, o := range ops[start:end] {
			if o.kind != '+' {
				aLen++
			}
			if o.kind != '-' {
				bLen++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", aStart+1, aLen, bStart+1, bLen)
		for _, o := range ops[start:end] {
			out.WriteByte(o.kind)
			out.WriteString(o.text)
			out.WriteByte('\n')
		}
		k = end
	}
	return out.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
