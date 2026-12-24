package config

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// fileConfig is the YAML file's shape. Its yaml tags are the set of known keys.
// A nil field is a key the file does not set.
type fileConfig struct {
	ListenAddr      *string `yaml:"listen_addr"`
	LogLevel        *string `yaml:"log_level"`
	ShutdownTimeout *string `yaml:"shutdown_timeout"`

	Upstreams map[string]upstreamFile `yaml:"upstreams"`
	Capture   captureFile             `yaml:"capture"`
	Hooks     hooksFile               `yaml:"hooks"`
	RateLimit ratelimitFile           `yaml:"ratelimit"`
	UI        uiFile                  `yaml:"ui"`
	Effects   effectsFile             `yaml:"effects"`
	Tracing   tracingFile             `yaml:"tracing"`
}

// upstreamFile is one upstreams.<name> block. Like fileConfig, its tags are the known
// keys.
type upstreamFile struct {
	BaseURL               *string `yaml:"base_url"`
	ConnectTimeout        *string `yaml:"connect_timeout"`
	TLSHandshakeTimeout   *string `yaml:"tls_handshake_timeout"`
	ResponseHeaderTimeout *string `yaml:"response_header_timeout"`
}

// captureFile is the capture block. Like fileConfig, its tags are the known keys.
type captureFile struct {
	Enabled      *string `yaml:"enabled"`
	Dir          *string `yaml:"dir"`
	QueueSize    *string `yaml:"queue_size"`
	Workers      *string `yaml:"workers"`
	MaxBodyBytes *string `yaml:"max_body_bytes"`
	MemoryLimit  *string `yaml:"memory_limit"`
	KeepDays     *string `yaml:"keep_days"`

	SecretAlerts secretAlertsFile `yaml:"secret_alerts"`
}

// fileMaps are the file's settings that are maps of names the user chose, so they have no
// fixed key and no env var.
type fileMaps struct {
	keys     map[string]keyFile // ratelimit.keys
	patterns map[string]string  // capture.secret_alerts.extra_patterns
	accounts map[string]string  // ui.accounts
}

// yamlKey is the yaml key of a struct field.
func yamlKey(f reflect.StructField) string {
	key, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	return key
}

// stringFields returns s's *string fields by yaml key.
func stringFields(s any) map[string]*string {
	v := reflect.ValueOf(s).Elem()
	t := v.Type()
	values := map[string]*string{}
	for i := range t.NumField() {
		if p, ok := v.Field(i).Interface().(*string); ok {
			values[yamlKey(t.Field(i))] = p
		}
	}
	return values
}

// fileValues returns f's fields by dotted key: "log_level", "upstreams.x.base_url",
// "capture.workers".
func fileValues(f *fileConfig) map[string]*string {
	values := stringFields(f)
	for name, u := range f.Upstreams {
		for field, p := range stringFields(&u) {
			values[upstreamKey(name, field)] = p
		}
	}
	for field, p := range stringFields(&f.Capture) {
		values[captureKey(field)] = p
	}
	secretAlertsValues(&f.Capture.SecretAlerts, values)
	for field, p := range stringFields(&f.Hooks) {
		values[hooksKey(field)] = p
	}
	for field, p := range stringFields(&f.RateLimit) {
		values[ratelimitKey(field)] = p
	}
	for field, p := range stringFields(&f.UI) {
		values[uiKey(field)] = p
	}
	effectsValues(&f.Effects, values)
	for field, p := range stringFields(&f.Tracing) {
		values[tracingKey(field)] = p
	}
	return values
}

// Load returns the configuration: defaults, then the file, then env (Config steps 1–6
// in specs/000-foundation/plan.md). Every error is an *Error.
func Load(opts Options) (Config, Source, error) {
	cfg := Defaults()
	src := Source{EnvOverrides: []string{}}
	// origin is where each key's value came from, for errors found after both are read.
	origin := map[string]string{}
	settings := settingsFor(opts.Upstreams)
	if len(opts.Upstreams) > 0 {
		cfg.Upstreams = make(map[string]Upstream, len(opts.Upstreams))
	}
	for _, spec := range opts.Upstreams {
		up, ok := defaultUpstream(spec)
		if !ok {
			return Config{}, Source{}, &Error{Key: upstreamKey(spec.Name, fieldBaseURL), Source: "default", Reason: reasonInvalidURL}
		}
		cfg.Upstreams[spec.Name] = up
	}

	path, data, err := readFile(opts)
	if err != nil {
		return Config{}, Source{}, err
	}
	var lines map[string]int // the file's line of each key it sets
	if path != "" {
		var values map[string]*string
		var named fileMaps
		values, named, lines, err = parseFile(path, data, opts.Upstreams)
		if err != nil {
			return Config{}, Source{}, err
		}
		for _, s := range settings {
			v := values[s.key]
			if v == nil {
				continue
			}
			if reason := s.apply(&cfg, *v); reason != "" {
				return Config{}, Source{}, &Error{Key: s.key, Source: path, Reason: reason, Line: lines[s.key]}
			}
			origin[s.key] = path
		}
		if err := applyKeys(&cfg, path, named.keys, lines); err != nil {
			return Config{}, Source{}, err
		}
		if err := applySecretPatterns(&cfg, path, named.patterns, lines); err != nil {
			return Config{}, Source{}, err
		}
		home := ""
		if opts.LookupEnv != nil {
			home, _ = opts.LookupEnv("HOME")
		}
		if err := applyAccounts(&cfg, path, home, named.accounts, lines); err != nil {
			return Config{}, Source{}, err
		}
		src.File = path
	}

	if opts.LookupEnv != nil {
		for _, s := range settings {
			name := envName(s.key)
			v, ok := opts.LookupEnv(name)
			// Set but empty counts as unset (ADR 0002).
			if !ok || v == "" {
				continue
			}
			if reason := s.apply(&cfg, v); reason != "" {
				return Config{}, Source{}, &Error{Key: s.key, Source: name, Reason: reason}
			}
			origin[s.key] = name
			src.EnvOverrides = append(src.EnvOverrides, s.key)
		}
	}
	if err := checkListeners(&cfg, origin, path, lines); err != nil {
		return Config{}, Source{}, err
	}
	if err := validateUI(&cfg, origin[uiListenKey]); err != nil {
		return Config{}, Source{}, err
	}
	if err := validateRateLimit(&cfg, src.File); err != nil {
		return Config{}, Source{}, err
	}
	if err := validateEffects(&cfg, origin); err != nil {
		return Config{}, Source{}, err
	}
	return cfg, src, nil
}

// readFile picks the file (step 1). It returns "" and no error when there is no file.
func readFile(opts Options) (string, []byte, error) {
	path, explicit := opts.Path, opts.Path != ""
	if !explicit {
		path = opts.DefaultPath
	}
	if path == "" {
		return "", nil, nil
	}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		return path, data, nil
	case errors.Is(err, fs.ErrNotExist) && !explicit:
		return "", nil, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", nil, &Error{Source: path, Reason: reasonFileNotFound}
	default:
		return "", nil, &Error{Source: path, Reason: reasonCannotRead}
	}
}

// syntaxLine matches yaml.v3's syntax errors, "yaml: line N: <problem>". Only N is
// kept: the problem text can quote the value.
var syntaxLine = regexp.MustCompile(`^yaml: line (\d+):`)

// parseFile checks the file's structure and returns its values and the line of each
// key it sets (steps 2–4).
func parseFile(path string, data []byte, specs []UpstreamSpec) (map[string]*string, fileMaps, map[string]int, error) {
	w := newFileWalker(path, specs)
	doc, err := w.parseSyntax(data)
	if err != nil {
		return nil, fileMaps{}, nil, err
	}
	if err := w.walkDocument(doc); err != nil {
		return nil, fileMaps{}, nil, err
	}
	values, named, err := w.decodeValues(data)
	if err != nil {
		return nil, fileMaps{}, nil, err
	}
	return values, named, w.lines, nil
}

// fileWalker holds the state shared by the steps that check a file's structure.
type fileWalker struct {
	path  string
	names map[string]bool // configured upstream names
	lines map[string]int  // line of each key the file sets
	seen  map[string]bool // dotted keys already met, for duplicate detection
}

// newFileWalker returns a walker for the file at path, with specs as the known upstreams.
func newFileWalker(path string, specs []UpstreamSpec) *fileWalker {
	names := map[string]bool{}
	for _, spec := range specs {
		names[spec.Name] = true
	}
	return &fileWalker{path: path, names: names, lines: map[string]int{}, seen: map[string]bool{}}
}

// fail builds the error for a problem with key at line.
func (w *fileWalker) fail(key, reason string, line int) error {
	return &Error{Key: key, Source: w.path, Reason: reason, Line: line}
}

// parseSyntax parses the YAML into a node tree, reporting a syntax error with its line.
func (w *fileWalker) parseSyntax(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		line := 0
		if m := syntaxLine.FindStringSubmatch(err.Error()); m != nil {
			line, _ = strconv.Atoi(m[1])
		}
		return nil, w.fail("", reasonMalformedYAML, line)
	}
	return &doc, nil
}

// entry checks one key node: a scalar key that is known and not repeated.
func (w *fileWalker) entry(dotted string, k *yaml.Node, isKnown bool) error {
	if !isKnown || k.Kind != yaml.ScalarNode {
		return w.fail(dotted, reasonUnknownKey, k.Line)
	}
	// yaml.v3 only checks duplicates when decoding into a map or struct.
	if w.seen[dotted] {
		return w.fail(dotted, reasonDuplicateKey, k.Line)
	}
	w.seen[dotted] = true
	return nil
}

// isNullNode reports a null value (`key:` or `key: ~`), which sets nothing at any depth.
func isNullNode(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == "!!null" }

// walkDocument checks the top-level keys and hands each known block to its walker.
func (w *fileWalker) walkDocument(doc *yaml.Node) error {
	root := documentRoot(doc)
	if root == nil {
		return nil
	}
	if root.Kind != yaml.MappingNode {
		return w.fail("", reasonNotMapping, root.Line)
	}
	known := stringFields(&fileConfig{})
	blocks := map[string]func(k, v *yaml.Node) error{
		"upstreams": w.walkUpstreams,
		"capture":   w.walkCapture,
		"hooks":     w.walkHooks,
		"ratelimit": w.walkRateLimit,
		"ui":        w.walkUI,
		"effects":   w.walkEffects,
		"tracing":   w.walkTracing,
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		_, isKnown := known[k.Value]
		walk, isBlock := blocks[k.Value]
		if err := w.entry(k.Value, k, isKnown || isBlock); err != nil {
			return err
		}
		if isBlock {
			if err := walk(k, v); err != nil {
				return err
			}
			continue
		}
		if v.Kind != yaml.ScalarNode {
			return w.fail(k.Value, reasonInvalidType, k.Line)
		}
		w.lines[k.Value] = k.Line
	}
	return nil
}

// walkFields checks a block of scalar fields: each key known under that block, each
// value a scalar. key gives a field's dotted key.
func (w *fileWalker) walkFields(v *yaml.Node, key func(string) string, fields map[string]*string) error {
	for j := 0; j+1 < len(v.Content); j += 2 {
		fk, fv := v.Content[j], v.Content[j+1]
		dotted := key(fk.Value)
		_, isKnown := fields[fk.Value]
		if err := w.entry(dotted, fk, isKnown); err != nil {
			return err
		}
		if fv.Kind != yaml.ScalarNode {
			return w.fail(dotted, reasonInvalidType, fk.Line)
		}
		w.lines[dotted] = fk.Line
	}
	return nil
}

// walkFlatBlock checks a block of one level of scalar fields (capture, hooks, ui, tracing).
func (w *fileWalker) walkFlatBlock(k, v *yaml.Node, key func(string) string, fields map[string]*string) error {
	if isNullNode(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		return w.fail(k.Value, reasonInvalidType, k.Line)
	}
	return w.walkFields(v, key, fields)
}

// walkCapture checks the block under `capture`: scalar fields, plus secret_alerts with
// lists and a map of its own.
func (w *fileWalker) walkCapture(k, v *yaml.Node) error {
	if v.Kind != yaml.MappingNode {
		return w.walkFlatBlock(k, v, captureKey, nil)
	}
	flat := *v
	flat.Content = nil
	for i := 0; i+1 < len(v.Content); i += 2 {
		fk, fv := v.Content[i], v.Content[i+1]
		if fk.Value != secretAlertsBlock {
			flat.Content = append(flat.Content, fk, fv)
			continue
		}
		if err := w.entry(captureKey(fk.Value), fk, true); err != nil {
			return err
		}
		if err := w.walkSecretAlerts(fk, fv); err != nil {
			return err
		}
	}
	return w.walkFlatBlock(k, &flat, captureKey, stringFields(&captureFile{}))
}

// walkHooks checks the block under `hooks`.
func (w *fileWalker) walkHooks(k, v *yaml.Node) error {
	return w.walkFlatBlock(k, v, hooksKey, stringFields(&hooksFile{}))
}

// walkTracing checks the block under `tracing`.
func (w *fileWalker) walkTracing(k, v *yaml.Node) error {
	return w.walkFlatBlock(k, v, tracingKey, stringFields(&tracingFile{}))
}

// walkEffects checks the block under `effects`: enabled, then files and network.
func (w *fileWalker) walkEffects(k, v *yaml.Node) error {
	if isNullNode(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		return w.fail(k.Value, reasonInvalidType, k.Line)
	}
	return walkEffectsBlock(v, w.entry, w.fail, w.lines)
}

// walkUpstreams checks the block under `upstreams`: names, then their fields.
func (w *fileWalker) walkUpstreams(k, v *yaml.Node) error {
	if isNullNode(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		return w.fail(k.Value, reasonInvalidType, k.Line)
	}
	knownFields := stringFields(&upstreamFile{})
	for i := 0; i+1 < len(v.Content); i += 2 {
		nk, nv := v.Content[i], v.Content[i+1]
		nameKey := "upstreams." + nk.Value
		if err := w.entry(nameKey, nk, w.names[nk.Value]); err != nil {
			return err
		}
		if isNullNode(nv) {
			continue
		}
		if nv.Kind != yaml.MappingNode {
			return w.fail(nameKey, reasonInvalidType, nk.Line)
		}
		key := func(field string) string { return upstreamKey(nk.Value, field) }
		if err := w.walkFields(nv, key, knownFields); err != nil {
			return err
		}
	}
	return nil
}

// walkRateLimit checks the block under `ratelimit`: scalar fields, plus `keys`
// with one block of rpm/tpm per name.
func (w *fileWalker) walkRateLimit(k, v *yaml.Node) error {
	if isNullNode(v) {
		return nil
	}
	if v.Kind != yaml.MappingNode {
		return w.fail(k.Value, reasonInvalidType, k.Line)
	}
	scalars := stringFields(&ratelimitFile{})
	for j := 0; j+1 < len(v.Content); j += 2 {
		fk, fv := v.Content[j], v.Content[j+1]
		dotted := ratelimitKey(fk.Value)
		_, isScalar := scalars[fk.Value]
		if err := w.entry(dotted, fk, isScalar || fk.Value == "keys"); err != nil {
			return err
		}
		if fk.Value != "keys" {
			if fv.Kind != yaml.ScalarNode {
				return w.fail(dotted, reasonInvalidType, fk.Line)
			}
			w.lines[dotted] = fk.Line
			continue
		}
		if err := w.walkRateLimitKeys(dotted, fk, fv); err != nil {
			return err
		}
	}
	return nil
}

// walkRateLimitKeys checks the `ratelimit.keys` block: one rpm/tpm block per key name.
func (w *fileWalker) walkRateLimitKeys(dotted string, fk, fv *yaml.Node) error {
	if isNullNode(fv) {
		return nil
	}
	if fv.Kind != yaml.MappingNode {
		return w.fail(dotted, reasonInvalidType, fk.Line)
	}
	knownKey := stringFields(&keyFile{})
	w.lines[dotted+"."] = fk.Line
	for i := 0; i+1 < len(fv.Content); i += 2 {
		nk, nv := fv.Content[i], fv.Content[i+1]
		nameKey := dotted + "." + nk.Value
		if err := w.entry(nameKey, nk, nk.Kind == yaml.ScalarNode); err != nil {
			return err
		}
		if nk.Value == "" {
			w.lines[dotted+"."] = nk.Line
		}
		if isNullNode(nv) {
			continue
		}
		if nv.Kind != yaml.MappingNode {
			return w.fail(nameKey, reasonInvalidType, nk.Line)
		}
		key := func(field string) string { return ratelimitKeyField(nk.Value, field) }
		if err := w.walkFields(nv, key, knownKey); err != nil {
			return err
		}
	}
	return nil
}

// decodeValues decodes the raw bytes into the file's values and its maps of named settings.
func (w *fileWalker) decodeValues(data []byte) (map[string]*string, fileMaps, error) {
	// (*Node).Decode has no KnownFields, so decode the raw bytes. After the walk
	// this fails only on a value the struct can't hold, like `!!int abc`. Its
	// message can quote the value, so only the reason is kept.
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f fileConfig
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) { // an empty or comment-only file
			return map[string]*string{}, fileMaps{}, nil
		}
		return nil, fileMaps{}, w.fail("", reasonInvalidConfig, 0)
	}
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, fileMaps{}, w.fail("", reasonMultipleDocuments, next.Line)
	}
	return fileValues(&f), fileMaps{f.RateLimit.Keys, f.Capture.SecretAlerts.ExtraPatterns, f.UI.Accounts}, nil
}

// documentRoot is the document's top node, or nil for an empty document: an empty
// or comment-only file, or a bare `---` or `~`.
func documentRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil
	}
	return root
}
