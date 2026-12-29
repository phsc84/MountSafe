// Package architecture holds no code; its tests check the structure of
// MountSafe. A package may import those below it:
//
//	cmd/mountsafe
//	internal/gui          the window, with the toolkit of safekit
//	internal/screen       what the window shows; plain Go
//	internal/opening      opens backups
//	internal/view         the tree of files
//	internal/blocks       reads single blocks
//	internal/winfsp       the driver
//	internal/restoresafe  the copy of RestoreSafe's code
//
// Besides that, nothing the program can reach changes a file
// (readonly_test.go).
package architecture
