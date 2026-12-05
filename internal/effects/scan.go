package effects

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
)

// tooBigError says a scan-mode folder went past effects.files.max_files or
// effects.files.scan_budget: the checkpoint stops and the folder is marked too big to watch.
type tooBigError struct{ why string }

func (e *tooBigError) Error() string { return "folder too big to watch: " + e.why }

// scanLimit is the most work a checkpoint of one scan-mode folder may do: how many files,
// and until when. A zero max or deadline is no limit on that axis.
type scanLimit struct {
	max      int
	deadline time.Time
	now      func() time.Time
}

// late reports an error once the deadline has passed.
func (l scanLimit) late() error {
	if l.now != nil && !l.deadline.IsZero() && l.now().After(l.deadline) {
		return &tooBigError{why: "scan budget used up"}
	}
	return nil
}

// ignored reports whether any part of rel, a slash-separated path, is a name in ignore.
func ignored(rel string, ignore map[string]bool) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if ignore[part] {
			return true
		}
	}
	return false
}

// scan walks root and returns every regular file under it, relative to it, skipping any
// path with a part named in ignore. Symlinks are not followed (AC4, scan mode). It stops
// with a *tooBigError past lim.
func scan(ctx context.Context, root string, ignore map[string]bool, lim scanLimit) ([]string, error) {
	var out []string
	var seen int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if path == root {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir // an unreadable folder is left out, not the whole walk
			}
			return nil
		}
		if path == root {
			return nil
		}
		if seen++; seen%64 == 0 { // folders count too: a tree of empty folders is work as well
			if err := lim.late(); err != nil {
				return err
			}
		}
		if ignore[d.Name()] {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		out = append(out, rel)
		if lim.max > 0 && len(out) > lim.max {
			return &tooBigError{why: fmt.Sprintf("more than %d files", lim.max)}
		}
		return nil
	})
	return out, err
}
