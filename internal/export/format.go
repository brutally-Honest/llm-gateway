package export

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/cost"
)

// Duration writes milliseconds as the session page does: 0.4s, 32s, 2m 05s or 1h 03m.
func Duration(ms int64) string {
	s := float64(ms) / 1000
	switch {
	case s < 10:
		return fmt.Sprintf("%.1fs", s)
	case s < 60:
		return fmt.Sprintf("%.0fs", math.Round(s))
	}
	total := int64(math.Round(s))
	if m := total / 60; m < 60 {
		return fmt.Sprintf("%dm %02ds", m, total%60)
	}
	return fmt.Sprintf("%dh %02dm", total/3600, total/60%60)
}

// Cost writes a cost total as the session page does: "$1.23", "< $0.01" for an amount
// that rounds below a cent and "≥ $1.23" for one that leaves calls out. One below a cent that
// leaves calls out is "< $0.01" too, as "≥ < $0.01" cannot be read. With no call priced the
// cost is "unknown", never a zero.
func Cost(t cost.TotalJSON) string {
	if t.Priced == 0 {
		return "unknown"
	}
	v, ok := new(big.Rat).SetString(t.USD)
	if !ok {
		return "unknown"
	}
	text := v.FloatString(2)
	if text == "0.00" && v.Sign() > 0 {
		return "< $0.01"
	}
	whole, frac, _ := strings.Cut(text, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	text = "$" + whole + "." + frac
	if t.Partial {
		text = "≥ " + text
	}
	return text
}
