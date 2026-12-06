package effects

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// makeTree writes n small text files, 100 to a folder, under dir.
func makeTree(b *testing.B, dir string, n int) {
	b.Helper()
	body := []byte("package x\n// a small text file of the kind a source tree is full of\n")
	for i := range n {
		d := filepath.Join(dir, "d"+strconv.Itoa(i/100))
		if i%100 == 0 {
			if err := os.MkdirAll(d, 0o755); err != nil {
				b.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(d, "f"+strconv.Itoa(i)+".go"), body, 0o644); err != nil {
			b.Fatal(err)
		}
	}
}

// benchRunner is a runner on a fresh store; unless limited it has the checkpoint limits lifted so the
// benchmark measures a whole scan whatever the defaults are.
func benchRunner(b *testing.B, limited bool) *Runner {
	b.Helper()
	st, err := store.Open(b.TempDir(), zap.NewNop())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = st.Close() })
	cfg := config.Defaults().Effects
	if !limited {
		cfg.Files.MaxFiles, cfg.Files.ScanBudget = 1<<30, time.Hour
	}
	r := NewRunner(cfg, st, nil, nil, zap.NewNop())
	r.temps, r.home = nil, ""
	b.Cleanup(func() { r.Close(context.Background()) })
	return r
}

// benchCheckpoint runs one checkpoint of the test session working in dir.
func benchCheckpoint(b *testing.B, r *Runner, dir string) {
	b.Helper()
	r.mu.Lock()
	s := r.sessions[testSession]
	if s == nil {
		s = &session{ident: testSession, tops: map[string]string{}, workDir: dir}
		r.sessions[testSession] = s
	}
	r.mu.Unlock()
	if err := r.runCheckpoint(b.Context(), s); err != nil {
		b.Fatal(err)
	}
}

// BenchmarkCheckpointScan times a checkpoint of a non-git folder (scan mode): the first
// one, which hashes every file and saves one snapshot row each, and a repeat one, which
// only walks and stats. The sizes pick the defaults of effects.files.max_files,
// scan_budget and batch_size (spec 052 D12).
func BenchmarkCheckpointScan(b *testing.B) {
	for _, n := range []int{1_000, 10_000, 50_000, 100_000} {
		dir := b.TempDir()
		makeTree(b, dir, n)
		b.Run(fmt.Sprintf("first/files=%d", n), func(b *testing.B) {
			for range b.N {
				b.StopTimer()
				r := benchRunner(b, false)
				b.StartTimer()
				benchCheckpoint(b, r, dir)
			}
		})
		// the shipped defaults: a folder past max_files is given up, not scanned whole
		b.Run(fmt.Sprintf("first-with-defaults/files=%d", n), func(b *testing.B) {
			for range b.N {
				b.StopTimer()
				r := benchRunner(b, true)
				b.StartTimer()
				benchCheckpoint(b, r, dir)
			}
		})
		b.Run(fmt.Sprintf("repeat/files=%d", n), func(b *testing.B) {
			r := benchRunner(b, false)
			benchCheckpoint(b, r, dir)
			b.ResetTimer()
			for range b.N {
				benchCheckpoint(b, r, dir)
			}
		})
	}
}

// BenchmarkSnapshotBatch times one SaveCheckpoint of n snapshot rows: how long one
// transaction holds the store's only writer. It picks effects.files.batch_size (D12).
func BenchmarkSnapshotBatch(b *testing.B) {
	for _, n := range []int{100, 500, 1_000, 2_000, 5_000, 10_000} {
		b.Run("rows="+strconv.Itoa(n), func(b *testing.B) {
			st, err := store.Open(b.TempDir(), zap.NewNop())
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = st.Close() })
			rows := make([]store.SnapshotRow, n)
			for i := range rows {
				rows[i] = store.SnapshotRow{Root: "/r", Path: "d" + strconv.Itoa(i/100) + "/f" + strconv.Itoa(i) + ".go",
					Size: 70, MtimeNS: int64(i), Hash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
			}
			b.ResetTimer()
			for range b.N {
				if err := st.SaveCheckpoint(b.Context(), testSession, store.Checkpoint{Upserts: rows}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
