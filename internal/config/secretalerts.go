package config

import (
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/brutally-honest/llm-gateway/internal/secretscan"
)

// SecretAlerts is capture.secret_alerts: which secret files and values a session's page
// points out (spec 063). It changes what is shown, never what is stored (ADR 0005).
type SecretAlerts struct {
	Enabled bool
	// ExtraPaths are secret files beside the built-in ones; IgnorePaths are never one.
	ExtraPaths, IgnorePaths []string
	// ExtraPatterns are text formats beside the built-in ones, sorted by name.
	ExtraPatterns []secretscan.Pattern
}

func defaultSecretAlerts() SecretAlerts {
	return SecretAlerts{Enabled: true, ExtraPaths: []string{}, IgnorePaths: []string{}}
}

// secretAlertsFile is the capture.secret_alerts block. Like fileConfig, its tags are the
// known keys.
type secretAlertsFile struct {
	Enabled       *string           `yaml:"enabled"`
	ExtraPaths    *[]string         `yaml:"extra_paths"`
	IgnorePaths   *[]string         `yaml:"ignore_paths"`
	ExtraPatterns map[string]string `yaml:"extra_patterns"`
}

const secretAlertsBlock = "secret_alerts"

func secretAlertsKey(field string) string { return captureKey(secretAlertsBlock) + "." + field }

// reasonInvalidPattern is the reason for a text pattern that is not RE2, matches the empty
// text, or has a name that cannot be shown.
const reasonInvalidPattern = "invalid pattern"

// secretAlertsValues adds the block's values to values, by dotted key; a list is joined
// with listSep. The patterns are not in it: they hold commas and are set in the file only.
func secretAlertsValues(f *secretAlertsFile, values map[string]*string) {
	values[secretAlertsKey("enabled")] = f.Enabled
	for field, l := range map[string]*[]string{"extra_paths": f.ExtraPaths, "ignore_paths": f.IgnorePaths} {
		var v *string // nil: the file does not set it
		if l != nil {
			s := strings.Join(*l, listSep)
			v = &s
		}
		values[secretAlertsKey(field)] = v
	}
}

func secretAlertsSettings() []setting {
	paths := func(field string, set func(*SecretAlerts, []string)) setting {
		return setting{secretAlertsKey(field), func(c *Config, v string) string {
			list := splitList(v)
			if slices.ContainsFunc(list, func(p string) bool { return !secretscan.ValidPath(p) }) {
				return reasonInvalidValue
			}
			set(&c.SecretAlerts, list)
			return ""
		}}
	}
	return []setting{
		{secretAlertsKey("enabled"), func(c *Config, v string) string {
			if v != "true" && v != "false" {
				return reasonInvalidValue
			}
			c.SecretAlerts.Enabled = v == "true"
			return ""
		}},
		paths("extra_paths", func(s *SecretAlerts, l []string) { s.ExtraPaths = l }),
		paths("ignore_paths", func(s *SecretAlerts, l []string) { s.IgnorePaths = l }),
	}
}

// applySecretPatterns checks and stores the file's extra_patterns. The error names the
// pattern's key, never its expression.
func applySecretPatterns(c *Config, path string, patterns map[string]string, lines map[string]int) error {
	for _, name := range slices.Sorted(maps.Keys(patterns)) {
		if !secretscan.ValidName(name) || !secretscan.ValidPattern(patterns[name]) {
			key := secretAlertsKey("extra_patterns")
			return &Error{Key: key, Source: path, Reason: reasonInvalidPattern, Line: lines[key+"."+name]}
		}
		c.SecretAlerts.ExtraPatterns = append(c.SecretAlerts.ExtraPatterns, secretscan.Pattern{Name: name, Expr: patterns[name]})
	}
	return nil
}

// walkSecretAlerts checks the block under capture.secret_alerts: a scalar, two lists of
// paths and a map of pattern names to expressions.
func (w *fileWalker) walkSecretAlerts(k, v *yaml.Node) error {
	if isNullNode(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		return w.fail(captureKey(k.Value), reasonInvalidType, k.Line)
	}
	for i := 0; i+1 < len(v.Content); i += 2 {
		fk, fv := v.Content[i], v.Content[i+1]
		dotted := secretAlertsKey(fk.Value)
		want, isKnown := map[string]yaml.Kind{"enabled": yaml.ScalarNode, "extra_paths": yaml.SequenceNode,
			"ignore_paths": yaml.SequenceNode, "extra_patterns": yaml.MappingNode}[fk.Value]
		if err := w.entry(dotted, fk, isKnown); err != nil {
			return err
		}
		w.lines[dotted] = fk.Line
		if isNullNode(fv) && fk.Value != "enabled" {
			continue
		}
		if fv.Kind != want {
			return w.fail(dotted, reasonInvalidType, fk.Line)
		}
		for j, item := range fv.Content {
			if item.Kind != yaml.ScalarNode || isNullNode(item) {
				return w.fail(dotted, reasonInvalidType, item.Line)
			}
			switch {
			case fv.Kind == yaml.SequenceNode && (item.Value == "" || strings.Contains(item.Value, listSep)):
				return w.fail(dotted, reasonInvalidValue, item.Line)
			case fv.Kind == yaml.MappingNode && j%2 == 0:
				if w.seen[dotted+"."+item.Value] {
					return w.fail(dotted, reasonDuplicateKey, item.Line)
				}
				w.seen[dotted+"."+item.Value], w.lines[dotted+"."+item.Value] = true, item.Line
			}
		}
	}
	return nil
}

// Rules are the rules these settings give, nil when the alerts are off. home is what "~/"
// stands for. Load has checked every value, so there is no error to return.
func (s SecretAlerts) Rules(home string) *secretscan.Rules {
	if !s.Enabled {
		return nil
	}
	r, err := secretscan.New(secretscan.Options{ExtraPaths: s.ExtraPaths, IgnorePaths: s.IgnorePaths, Patterns: s.ExtraPatterns, Home: home})
	if err != nil {
		return nil
	}
	return r
}
