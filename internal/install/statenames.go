package install

import (
	"path/filepath"

	"github.com/brutally-honest/llm-gateway/internal/identity"
	"github.com/brutally-honest/llm-gateway/internal/recording"
	"github.com/brutally-honest/llm-gateway/internal/startup"
	"github.com/brutally-honest/llm-gateway/internal/uncaptured"
)

// stateName is the base name each state file has, taken from the package that writes it,
// so the purge checks cannot drift from what the gateway makes.
func stateName(path func(func(string) (string, bool)) (string, bool)) string {
	p, _ := path(func(k string) (string, bool) { return "/", k == "HOME" })
	return filepath.Base(p)
}

var (
	tokenName      = stateName(identity.Path)
	uncapturedName = stateName(uncaptured.Path)
	startupName    = stateName(startup.Path)
	recordingName  = stateName(recording.Path)
)
