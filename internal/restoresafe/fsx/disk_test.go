//go:build windows

package fsx

import "testing"

func TestReadFreeSpaceOfAnExistingPath(t *testing.T) {
	t.Parallel()

	if free := ReadFreeSpace(t.TempDir()); free.Err != nil || free.Bytes == 0 || free.Known() != int64(free.Bytes) {
		t.Fatalf("free space of the temp dir: %+v", free)
	}
}

func TestReadFreeSpaceOfAPathWindowsRefuses(t *testing.T) {
	t.Parallel()

	if free := ReadFreeSpace("C:/bad\x00path"); free.Err == nil || free.Known() != -1 {
		t.Fatalf("a path with a NUL byte has no free space: %+v", free)
	}
}

func TestQueryDiskSpaceReturnsFreeAndTotal(t *testing.T) {
	free, total, err := QueryDiskSpace(t.TempDir())
	if err != nil || total == 0 || free > total {
		t.Fatalf("expected free <= total > 0, got free=%d total=%d err=%v", free, total, err)
	}
}

func TestFileSystemNameOfTheTempFolder(t *testing.T) {
	t.Parallel()

	name, err := FileSystemName(t.TempDir())
	if err != nil || name == "" {
		t.Fatalf("expected a file system name, got %q, %v", name, err)
	}
	if _, err := FileSystemName("C:/bad\x00path"); err == nil {
		t.Fatal("expected FileSystemName to fail for a path with a NUL byte")
	}
}
