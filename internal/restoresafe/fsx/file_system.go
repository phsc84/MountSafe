package fsx

import (
	"errors"
	"io/fs"
	"os"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// ValidateSourceDirectory checks that resolved is an accessible, readable directory.
// The messages don't name it: they show next to the folder's name and path.
func ValidateSourceDirectory(resolved string) error {
	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return problem.New("The folder doesn't exist.").WithCause(err).WithRemedy("Connect its drive, or correct the path under source_directories in config.yaml.")
		}
		return problem.New("The folder can't be opened: " + problem.Reason(err) + ".").WithCause(err).WithRemedy("Check that its drive is connected and that you may read it.")
	}
	if !info.IsDir() {
		return problem.New("This is a file, not a folder.").WithRemedy("Put the folder it is in under source_directories in config.yaml.")
	}
	if _, err := os.ReadDir(resolved); err != nil {
		return problem.New("The folder can't be read: " + problem.Reason(err) + ".").WithCause(err).WithRemedy("Check that you may read it.")
	}
	return nil
}
