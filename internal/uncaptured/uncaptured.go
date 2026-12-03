// Package uncaptured is the record of runs that started without the gateway: the client's
// shell function appends one line (Unix seconds) to a file when the gateway does not
// answer, and the UI and doctor count the lines since the gateway's last start (spec 051).
//
// The file's absolute path is resolved once, by `gateway install`, and written into the
// shell function, the service's command line and install-state.json, so the shell and the
// service never disagree about it.
package uncaptured

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/startup"
)

const (
	fileName = "uncaptured-runs"
	// maxRead is how much of the file's end is read: the file is tiny, this is a bound.
	maxRead = 1 << 20
)

// Path is the record's file: $XDG_STATE_HOME/llm-gateway/uncaptured-runs, else
// ~/.local/state/llm-gateway/uncaptured-runs (the rule of the startup-error record). False
// when neither XDG_STATE_HOME nor HOME is an absolute path.
func Path(lookupEnv func(string) (string, bool)) (string, bool) {
	dir, ok := startup.StateDir(lookupEnv)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, fileName), true
}

// Count is the number of lines in the file at path whose timestamp is at or after since;
// a zero since counts every line. A missing file is zero runs. Lines that are not a Unix
// time in seconds are skipped. Only the newest 1 MiB is read.
func Count(path string, since time.Time) (int, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, errors.New("not a regular file")
	}
	cut := false
	if st.Size() > maxRead {
		if _, err := f.Seek(st.Size()-maxRead, io.SeekStart); err != nil {
			return 0, err
		}
		cut = true
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRead))
	if err != nil {
		return 0, err
	}
	if cut { // the first line is probably partial
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return 0, nil
		}
		data = data[i+1:]
	}
	n := 0
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		ts, err := strconv.ParseInt(string(bytes.TrimSpace(line)), 10, 64)
		if err != nil || ts < 0 {
			continue
		}
		if since.IsZero() || ts >= since.Unix() {
			n++
		}
	}
	return n, nil
}
