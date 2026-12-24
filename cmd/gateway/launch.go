package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/launch"
)

// exitNotTagged says the launch gets no settings file of its own, and that the reason is on
// stderr. The shell function prints its own line for any other status.
const exitNotTagged = 1

const (
	launchUsage = claudecode.LaunchCommand + " -dir <abs path> -settings <file>"
	launchSweep = claudecode.LaunchCommand + " -dir <abs path> -sweep"
)

// runLaunchSettings is `gateway launch-settings`, which the claude function runs (spec 065).
// It writes the settings file of the launch that is starting, a copy of -settings tagged with
// a fresh launch id, and prints its path. With no proxy in -settings there is nothing to tag
// and it prints -settings itself. It must be run with `$(exec …)`, so its parent is the
// process that turns into the client: the file's name holds that pid. Both forms remove the
// files of launches that are no longer running; -sweep does nothing else.
//
// When the file cannot be made it prints one line on stderr and exits 1; the line holds no
// path, no id and nothing from the settings.
func runLaunchSettings(d deps) int {
	flags := flag.NewFlagSet(claudecode.LaunchCommand, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("dir", "", "the folder of the launches' settings files (absolute path)")
	settings := flags.String("settings", "", "the installed settings file")
	sweep := flags.Bool("sweep", false, "only remove the files of launches that ended")
	switch err := flags.Parse(d.args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		printUsage(d.stdout, launchUsage, launchSweep)
		return exitOK
	case err != nil, flags.NArg() > 0, !filepath.IsAbs(*dir), (*settings == "") != *sweep:
		printUsage(d.errOut(), launchUsage, launchSweep)
		return exitConfig
	}
	launch.Sweep(*dir)
	if *sweep {
		return exitOK
	}
	path, why := launchSettings(*dir, *settings, os.Getppid())
	if why != "" {
		_, _ = fmt.Fprintf(d.errOut(), "%s (%s); run gateway doctor\n", claudecode.NotTagged, why)
		return exitNotTagged
	}
	_, _ = fmt.Fprintln(d.stdout, path)
	return exitOK
}

// launchSettings is the settings file the launch running as pid is to use, or why it could
// not be made.
func launchSettings(dir, settings string, pid int) (path, why string) {
	doc, err := os.ReadFile(settings)
	if err != nil {
		return "", "its settings file could not be read: " + launch.Reason(err)
	}
	id, err := launch.NewID()
	if err != nil {
		return "", "no random id"
	}
	tagged, ok, err := claudecode.TagSettings(doc, id)
	switch {
	case err != nil:
		return "", err.Error()
	case !ok:
		return settings, ""
	}
	if path, err = launch.Write(dir, pid, id, tagged); err != nil {
		return "", "its settings file could not be written: " + launch.Reason(err)
	}
	return path, ""
}
