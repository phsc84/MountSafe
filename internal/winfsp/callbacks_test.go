//go:build windows

package winfsp

import (
	"encoding/binary"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fakeDrive is a drive that WinFsp doesn't know, for calling the callbacks
// directly.
func fakeDrive(t *testing.T, fs FS) uintptr {
	t.Helper()
	sd, err := ownerReadsOnly()
	if err != nil {
		t.Fatal(err)
	}
	d := &Drive{fs: fs, sd: sd, open: map[uint64]int{}, Lost: make(chan struct{})}
	handle := uintptr(unsafe.Pointer(d)) // any number that is unique
	drives.Store(handle, d)
	t.Cleanup(func() { drives.Delete(handle) })
	return handle
}

func name(t *testing.T, s string) *uint16 {
	t.Helper()
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestUnknownDrive: a request for a drive that isn't there any more gets an
// error and touches nothing.
func TestUnknownDrive(t *testing.T) {
	const handle = 0xDEAD
	var (
		n    uint32
		b    byte
		file = name(t, `\a`)
	)
	for what, status := range map[string]uintptr{
		"volume":           getVolumeInfo(handle, nil),
		"security by name": getSecurityByName(handle, file, nil, nil, nil),
		"security":         getSecurity(handle, 1, nil, nil),
		"open":             openNode(handle, file, 0, 0, nil, nil),
		"info":             getFileInfo(handle, 1, nil),
		"read":             readFile(handle, 1, &b, 0, 1, &n),
		"folder":           readDirectory(handle, 1, nil, nil, &b, 1, &n),
	} {
		if status != statusNoSuchDevice {
			t.Errorf("%s: %#x", what, status)
		}
	}
	if cleanup(handle, 1, nil, 0) != 0 || dispatcherStopped(handle, 1) != 0 {
		t.Error("cleanup and stop return nothing")
	}
}

// TestWrongKind: reading a folder as a file, listing a file, and reading
// behind the end are refused, and so is every change.
func TestWrongKind(t *testing.T) {
	fs := newFakeFS()
	file := fs.add(`\file.txt`, []byte("content"), false)
	handle := fakeDrive(t, fs)
	var n uint32 = 99
	b := make([]byte, 100)
	root := uintptr(fs.Lookup(`\`).ID())
	if s := readFile(handle, root, &b[0], 0, 10, &n); s != statusFileIsADirectory || n != 0 {
		t.Errorf("a folder is read: %#x, %d bytes", s, n)
	}
	if s := readDirectory(handle, uintptr(file.ID()), nil, nil, &b[0], 100, &n); s != statusNotADirectory {
		t.Errorf("a file is listed: %#x", s)
	}
	if s := readFile(handle, uintptr(file.ID()), &b[0], 7, 10, &n); s != statusEndOfFile || n != 0 {
		t.Errorf("behind the end: %#x, %d bytes", s, n)
	}
	if s := readFile(handle, uintptr(file.ID()), &b[0], 3, 100, &n); s != statusSuccess || string(b[:n]) != "tent" {
		t.Errorf("up to the end: %#x, %q", s, b[:n])
	}
	if refuseCreate(0, 0, 0, 0, 0, 0, 0, 0, 0) != statusMediaWriteProtect || refuseOverwrite(0, 0, 0, 0, 0, 0) != statusMediaWriteProtect {
		t.Error("a change isn't refused")
	}
}

// TestSecurityBuffer: a buffer that is too small gets the size it needs and
// nothing is written into it.
func TestSecurityBuffer(t *testing.T) {
	handle := fakeDrive(t, newFakeFS())
	buf := make([]byte, 1000)
	size := uintptr(4)
	if s := getSecurity(handle, 1, unsafe.Pointer(&buf[0]), &size); s != statusBufferOverflow || size <= 4 {
		t.Errorf("too small: %#x, needs %d", s, size)
	}
	for _, b := range buf {
		if b != 0 {
			t.Fatal("written into a buffer that is too small")
		}
	}
	need := size
	if s := getSecurity(handle, 1, unsafe.Pointer(&buf[0]), &size); s != statusSuccess || size != need {
		t.Errorf("large enough: %#x, %d", s, size)
	}
	if got := (*windows.SECURITY_DESCRIPTOR)(unsafe.Pointer(&buf[0])); !got.IsValid() {
		t.Error("the copy isn't valid")
	}
	if s := getSecurity(handle, 1, nil, nil); s != statusSuccess {
		t.Errorf("without a buffer: %#x", s)
	}
}

// TestLost: only a drive that ends by itself is reported, and once.
func TestLost(t *testing.T) {
	handle := fakeDrive(t, newFakeFS())
	d := driveOf(handle)
	d.closing.Store(true)
	dispatcherStopped(handle, 1)
	select {
	case <-d.Lost:
		t.Fatal("closing counts as lost")
	default:
	}
	d.closing.Store(false)
	dispatcherStopped(handle, 1)
	dispatcherStopped(handle, 1)
	select {
	case <-d.Lost:
	default:
		t.Error("the end isn't reported")
	}
}

func TestFiletime(t *testing.T) {
	for ns, want := range map[int64]uint64{
		0:                    0, // unknown
		100:                  116444736000000001,
		-100:                 116444735999999999,
		-9223372036854775808: 24211015631452242, // 1677, the earliest
	} {
		if got := filetime(ns); got != want {
			t.Errorf("%d: %d, want %d", ns, got, want)
		}
	}
	info := Info{Size: 1, Written: 100}
	fs := newFakeFS()
	n := fs.add(`\a`, []byte("a"), false)
	n.info = info
	var fi fileInfo
	fillInfo(&fi, n)
	if fi.ChangeTime != fi.LastWriteTime || fi.AllocationSize != 4096 || fi.FileAttributes != windows.FILE_ATTRIBUTE_NORMAL {
		t.Errorf("%+v", fi)
	}
}

// TestFolderInParts: WinFsp asks for a folder in parts, each after the last
// name of the part before. Together they are the whole folder, once.
func TestFolderInParts(t *testing.T) {
	needWinFsp(t)
	lib, err := load()
	if err != nil {
		t.Fatal(err)
	}
	fs := newFakeFS()
	dir := fs.add(`\Folder`, nil, true)
	all := []string{".", ".."}
	for _, n := range []string{"!before the dots", "a", "B", "c"} { // "!" sorts before "."
		fs.add(`\Folder\`+n, nil, false)
		all = append(all, n)
	}
	handle := fakeDrive(t, fs)
	driveOf(handle).lib = lib

	// part returns the names after marker that fit, and whether the folder
	// ends there.
	part := func(id uint64, marker *uint16, length int) (names []string, end bool) {
		buf := make([]byte, length)
		var n uint32 = 99
		if s := readDirectory(handle, uintptr(id), nil, marker, &buf[0], uintptr(length), &n); s != statusSuccess {
			t.Fatalf("status %#x", s)
		}
		for off := 0; off+2 <= int(n); {
			size := int(binary.LittleEndian.Uint16(buf[off:]))
			if size == 0 {
				return names, true
			}
			chars := buf[off+int(unsafe.Sizeof(dirInfoHeader{})) : off+size]
			name := make([]uint16, len(chars)/2)
			for i := range name {
				name[i] = binary.LittleEndian.Uint16(chars[2*i:])
			}
			names = append(names, windows.UTF16ToString(name))
			off += (size + 7) &^ 7
		}
		return names, false
	}

	if got, end := part(dir.ID(), nil, 4096); !slices.Equal(got, all) || !end {
		t.Errorf("the whole folder: %q, end %v", got, end)
	}
	if got, end := part(fs.Lookup(`\`).ID(), nil, 4096); !slices.Equal(got, []string{"Folder"}) || !end {
		t.Errorf("the root: %q, end %v", got, end)
	}
	for i, after := range all {
		if got, end := part(dir.ID(), name(t, after), 4096); !slices.Equal(got, all[i+1:]) || !end {
			t.Errorf("after %q: %q, end %v", after, got, end)
		}
	}
	for _, length := range []int{150, 300, 450} { // room for one name, two, three
		var got []string
		var marker *uint16
		for range 2 * len(all) {
			names, end := part(dir.ID(), marker, length)
			got = append(got, names...)
			if end {
				break
			}
			if len(names) == 0 {
				t.Fatalf("%d bytes: nothing after %q", length, got)
			}
			marker = name(t, names[len(names)-1])
		}
		if !slices.Equal(got, all) {
			t.Errorf("in parts of %d bytes: %q", length, got)
		}
	}
}

func TestDriveAndFileInfo(t *testing.T) {
	fs := newFakeFS()
	file := fs.add(`\file.txt`, []byte("content"), false)
	handle := fakeDrive(t, fs)
	var v volumeInfo
	if s := getVolumeInfo(handle, &v); s != statusSuccess || v.TotalSize != 7 || v.FreeSize != 0 || windows.UTF16ToString(v.VolumeLabel[:v.VolumeLabelLength/2]) != "Trial" {
		t.Errorf("the drive: %#x, %+v", s, v)
	}
	var fi fileInfo
	if s := getFileInfo(handle, uintptr(file.ID()), &fi); s != statusSuccess || fi.FileSize != 7 || fi.IndexNumber != file.ID() {
		t.Errorf("the file: %#x, %+v", s, fi)
	}
}
