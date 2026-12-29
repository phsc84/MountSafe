// Package winfsp shows a read-only file system as a Windows drive, through
// the driver WinFsp (spec 6). It calls winfsp-x64.dll directly, without cgo,
// and knows nothing of backups: what the drive holds comes from an FS.
//
// WinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos,
// https://github.com/winfsp/winfsp
package winfsp
