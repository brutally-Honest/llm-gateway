package claudecode

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

var _ timeline.AccountFolderReader = Profile{}

// AccountFolder reads the Claude config folder (~/.claude, or what CLAUDE_CONFIG_DIR names)
// from a hook payload: a session's transcript is <config folder>/projects/<project>/<id>.jsonl,
// so the folder is what comes before the last "/projects/" (spec 064).
func (Profile) AccountFolder(payload []byte) (string, bool) {
	var v struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if json.Unmarshal(payload, &v) != nil || !filepath.IsAbs(v.TranscriptPath) {
		return "", false
	}
	p := filepath.Clean(v.TranscriptPath)
	i := strings.LastIndex(p, "/projects/")
	if i <= 0 {
		return "", false
	}
	return p[:i], true
}
