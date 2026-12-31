package store

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"time"
)

// PlanDir is PlanPrune for a store nobody has opened, for install's preview. It only reads:
// it migrates nothing, and refuses a store of another schema as OpenReader does.
func PlanDir(ctx context.Context, dir string, cutoff time.Time) (PrunePlan, error) {
	r, err := OpenReader(dir)
	if err != nil {
		return PrunePlan{Cutoff: cutoff}, err
	}
	if err := r.Close(); err != nil {
		return PrunePlan{Cutoff: cutoff}, err
	}
	return (&Store{dir: dir, path: filepath.Join(dir, DBName)}).PlanPrune(ctx, cutoff)
}

// SessionCount is how many sessions the store in dir holds, read as PlanDir reads.
func SessionCount(ctx context.Context, dir string) (int, error) {
	r, err := OpenReader(dir)
	if err != nil {
		return 0, err
	}
	defer func() { _ = r.Close() }()
	var n int
	// Every session's last activity is before the end of time.
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+planSessionsSQL+`)`, int64(math.MaxInt64)).Scan(&n); err != nil {
		return 0, fmt.Errorf("store %s: count sessions: %w", r.path, err)
	}
	return n, nil
}
