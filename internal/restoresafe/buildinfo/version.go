// Package buildinfo holds the application version stamped by the build.
package buildinfo

// Version is the RestoreSafe application version. build-release.ps1 and
// build-dev.ps1 stamp it with
// -ldflags "-X github.com/phsc84/mountsafe/internal/restoresafe/buildinfo.Version=<version>" from
// winres/winres.json, so any package can record it without threading the
// value through call signatures. build-dev.ps1 appends the time and
// the commit, as in "2.4.0+dev.20261226T1010Z.5c924b2", so a development build
// can be told from a release.
//
// It is written as the first line of a freshly created log file (see NewLogger)
// so the tool version that produced a backup can be identified later from the
// log that travels alongside the backup. Defaults to "dev" for un-stamped builds.
var Version = "dev"
