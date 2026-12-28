package config

import "os"

// Stamp tells whether a configuration file has changed since it was read:
// two stamps are equal when the file wasn't written in between. The stamp
// of a file that isn't there is the zero Stamp.
type Stamp struct {
	modified int64 // nanoseconds since 1970
	size     int64
}

// StampOf returns the stamp of the file at path. Take it before the file is
// read: a change during the reading is then noticed afterwards.
func StampOf(path string) Stamp {
	info, err := os.Stat(path)
	if err != nil {
		return Stamp{}
	}
	return Stamp{modified: info.ModTime().UnixNano(), size: info.Size()}
}
