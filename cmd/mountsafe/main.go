// Command mountsafe shows a RestoreSafe backup as a drive that can only be
// read.
package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/phsc84/mountsafe/internal/gui"
	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"

	"golang.org/x/sys/windows"
)

func main() {
	// Load DLLs from System32 only: a planted DLL beside the program must
	// never be loaded. WinFsp's is loaded by its full path.
	windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32) //nolint:errcheck // nothing safer to fall back to
	exe, err := os.Executable()
	if err != nil {
		gui.ShowError(problem.Errorf("MountSafe can't find its own folder: %w.", err))
		os.Exit(1)
	}
	if err := gui.Run(options(filepath.Dir(exe))); err != nil {
		gui.ShowError(problem.Errorf("MountSafe can't start: %w.", err))
		os.Exit(1)
	}
}

// options takes the backup directory from the config.yaml in dir, which it
// only reads. Without that file, the user chooses the directory.
func options(dir string) gui.Options {
	name := filepath.Join(dir, "config.yaml")
	if _, err := os.Stat(name); errors.Is(err, fs.ErrNotExist) {
		return gui.Options{}
	}
	c, err := config.Load(name)
	if err != nil {
		return gui.Options{ConfigErr: err}
	}
	return gui.Options{Dir: filepath.Clean(fsx.ResolveDir(c.BackupDirectory, dir))}
}
