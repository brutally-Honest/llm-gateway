// Package recording is the record of whether the user has app sessions recorded, and since when.
// `gateway install` writes it, also when it leaves recording off without asking, and the gateway reads it before it reads a
// session file: a call made while recording was off is never taken (spec 076, D33).
//
// No record means that no answer is known: the hooks were added by hand, or by an install from
// before the record, or install was never run. Sessions are then recorded as their hooks come in.
package recording

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/startup"
)

// FileName is the record's name in the gateway's state folder.
const FileName = "app-recording.json"

// Record is the answer.
type Record struct {
	On bool `json:"on"`
	// Since is when it became so.
	Since time.Time `json:"since"`
	// File is the settings file the hooks are in, or were.
	File string `json:"file,omitempty"`
	// Left says, when it is off, that the hooks could not be taken out of File: finding them there
	// does not mean that the user added them since.
	Left bool `json:"left,omitempty"`
}

// Path is the record's file. False when the state folder is not known.
func Path(lookupEnv func(string) (string, bool)) (string, bool) {
	dir, ok := startup.StateDir(lookupEnv)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, FileName), true
}

// Read is the record at path; nil when there is none.
func Read(path string) (*Record, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("recording record: %w", err)
	}
	if r.Since.IsZero() {
		return nil, errors.New("recording record: no time")
	}
	return &r, nil
}

// Write replaces the record at path in one step.
func Write(path string, r Record) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+FileName+"-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
