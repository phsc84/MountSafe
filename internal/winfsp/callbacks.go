//go:build windows

package winfsp

import (
	"errors"
	"io"
	"sort"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// callbacks builds the functions WinFsp calls, once: Windows frees no
// callback. They run on threads of WinFsp, many at a time.
var callbacks = sync.OnceValue(func() *operations {
	return &operations{
		GetVolumeInfo:     syscall.NewCallback(getVolumeInfo),
		GetSecurityByName: syscall.NewCallback(getSecurityByName),
		Create:            syscall.NewCallback(refuseCreate),
		Overwrite:         syscall.NewCallback(refuseOverwrite),
		Open:              syscall.NewCallback(openNode),
		Cleanup:           syscall.NewCallback(cleanup),
		Close:             syscall.NewCallback(closeNode),
		Read:              syscall.NewCallback(readFile),
		GetFileInfo:       syscall.NewCallback(getFileInfo),
		GetSecurity:       syscall.NewCallback(getSecurity),
		ReadDirectory:     syscall.NewCallback(readDirectory),
		DispatcherStopped: syscall.NewCallback(dispatcherStopped),
	}
})

func driveOf(handle uintptr) *Drive {
	if d, ok := drives.Load(handle); ok {
		return d.(*Drive)
	}
	return nil
}

func getVolumeInfo(handle uintptr, info *volumeInfo) uintptr {
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	*info = volumeInfo{TotalSize: uint64(d.fs.Size())}
	n := copy(info.VolumeLabel[:], utf16.Encode([]rune(d.fs.Label())))
	info.VolumeLabelLength = uint16(n * 2)
	return statusSuccess
}

func getSecurityByName(handle uintptr, name *uint16, attributes *uint32, sd unsafe.Pointer, size *uintptr) uintptr {
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	node, status := d.find(name)
	if node == nil {
		return status
	}
	if attributes != nil {
		*attributes = attributesOf(node.Info())
	}
	return d.copySecurity(sd, size)
}

func getSecurity(handle, _ uintptr, sd unsafe.Pointer, size *uintptr) uintptr {
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	return d.copySecurity(sd, size)
}

func (d *Drive) copySecurity(sd unsafe.Pointer, size *uintptr) uintptr {
	if size == nil {
		return statusSuccess
	}
	have, need := *size, uintptr(d.sd.Length())
	*size = need
	if need > have {
		return statusBufferOverflow
	}
	if sd != nil {
		copy(unsafe.Slice((*byte)(sd), need), unsafe.Slice((*byte)(unsafe.Pointer(d.sd)), need))
	}
	return statusSuccess
}

// find looks a path up; without a node, the status says whether its folder
// exists, which programs rely on.
func (d *Drive) find(name *uint16) (Node, uintptr) {
	path := windows.UTF16PtrToString(name)
	if n := d.fs.Lookup(path); n != nil {
		return n, statusSuccess
	}
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] != '\\' {
			continue
		}
		if parent := d.fs.Lookup(path[:max(i, 1)]); parent == nil || !parent.Info().Dir {
			return nil, statusObjectPathNotFound
		}
		break
	}
	return nil, statusObjectNameNotFound
}

func openNode(handle uintptr, name *uint16, _, _ uintptr, context *uintptr, info *openFileInfo) uintptr {
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	node, status := d.find(name)
	if node == nil {
		return status
	}
	*context = uintptr(node.ID())
	fillInfo(&info.Info, node)
	// The name in its original case, for programs that ask for the final path.
	exact := utf16.Encode([]rune(node.Path()))
	if size := uint16(len(exact) * 2); info.NormalizedName != nil && size <= info.NormalizedNameSize {
		copy(unsafe.Slice(info.NormalizedName, len(exact)), exact)
		info.NormalizedNameSize = size
	}
	if !node.Info().Dir {
		d.opened(node)
	}
	return statusSuccess
}

// refuseCreate and refuseOverwrite are there because WinFsp opens nothing
// for a file system without them. They only refuse.
func refuseCreate(_, _, _, _, _, _, _, _, _ uintptr) uintptr { return statusMediaWriteProtect }

func refuseOverwrite(_, _, _, _, _, _ uintptr) uintptr { return statusMediaWriteProtect }

func cleanup(handle, context uintptr, _ *uint16, _ uintptr) uintptr {
	if d := driveOf(handle); d != nil {
		if node := d.fs.ByID(uint64(context)); node != nil && !node.Info().Dir {
			d.cleaned(node)
		}
	}
	return 0
}

// closeNode has nothing to free: a node lives as long as the drive.
func closeNode(_, _ uintptr) uintptr { return 0 }

func getFileInfo(handle, context uintptr, info *fileInfo) uintptr {
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	fillInfo(info, d.fs.ByID(uint64(context)))
	return statusSuccess
}

func readFile(handle, context uintptr, buffer *byte, offset, length uintptr, transferred *uint32) uintptr {
	*transferred = 0
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	node := d.fs.ByID(uint64(context))
	if node.Info().Dir {
		return statusFileIsADirectory
	}
	if uint64(offset) >= uint64(node.Info().Size) {
		return statusEndOfFile
	}
	n, err := node.ReadAt(unsafe.Slice(buffer, int(uint32(length))), int64(offset))
	if err != nil && !errors.Is(err, io.EOF) {
		// Never a part of the data: what was read may be all right, but the
		// program must learn that the file isn't.
		return statusDeviceDataError
	}
	*transferred = uint32(n)
	return statusSuccess
}

func readDirectory(handle, context uintptr, _, marker *uint16, buffer *byte, length uintptr, transferred *uint32) uintptr {
	*transferred = 0
	d := driveOf(handle)
	if d == nil {
		return statusNoSuchDevice
	}
	dir := d.fs.ByID(uint64(context))
	if !dir.Info().Dir {
		return statusNotADirectory
	}
	add := func(di *dirInfo) bool {
		added, _, _ := syscall.SyscallN(d.lib.addDirInfo, uintptr(unsafe.Pointer(di)), uintptr(unsafe.Pointer(buffer)), uintptr(uint32(length)), uintptr(unsafe.Pointer(transferred)))
		return byte(added) != 0
	}
	children, after := dir.Children(), ""
	if marker != nil {
		after = windows.UTF16PtrToString(marker)
	}
	// "." and ".." come first; the root has neither.
	if dir.Path() != `\` {
		if after == "" && !add(entry(dir, ".")) {
			return statusSuccess
		}
		if (after == "" || after == ".") && !add(entry(d.parent(dir), "..")) {
			return statusSuccess
		}
	}
	first := 0
	if after != "" && after != "." && after != ".." {
		key := Fold(after)
		first = sort.Search(len(children), func(i int) bool { return Fold(NameOf(children[i])) > key })
	}
	for _, child := range children[first:] {
		if !add(entry(child, NameOf(child))) {
			return statusSuccess
		}
	}
	add(nil) // the end of the folder
	return statusSuccess
}

func (d *Drive) parent(n Node) Node {
	p := n.Path()
	i := len(p) - len(NameOf(n)) - 1
	return d.fs.Lookup(p[:max(i, 1)])
}

func entry(n Node, name string) *dirInfo {
	di := &dirInfo{}
	fillInfo(&di.Info, n)
	chars := copy(di.Name[:], utf16.Encode([]rune(name)))
	di.Size = uint16(int(unsafe.Sizeof(di.dirInfoHeader)) + chars*2)
	return di
}

func dispatcherStopped(handle, _ uintptr) uintptr {
	if d := driveOf(handle); d != nil && !d.closing.Load() {
		d.lostOnce.Do(func() { close(d.Lost) })
	}
	return 0
}

func attributesOf(i Info) uint32 {
	a := i.Attributes
	if i.Dir {
		return a | windows.FILE_ATTRIBUTE_DIRECTORY
	}
	if a == 0 {
		return windows.FILE_ATTRIBUTE_NORMAL
	}
	return a
}

func fillInfo(to *fileInfo, n Node) {
	i := n.Info()
	*to = fileInfo{
		FileAttributes: attributesOf(i),
		CreationTime:   filetime(i.Created),
		LastAccessTime: filetime(i.Written),
		LastWriteTime:  filetime(i.Written),
		ChangeTime:     filetime(i.Changed),
		IndexNumber:    n.ID(),
	}
	if i.Changed == 0 {
		to.ChangeTime = to.LastWriteTime
	}
	if !i.Dir {
		to.FileSize = uint64(i.Size)
		to.AllocationSize = (uint64(i.Size) + 4095) &^ 4095
	}
}

// filetime converts nanoseconds since 1970 to 100 ns since 1601. Times
// before 1601 don't exist in Windows.
func filetime(ns int64) uint64 {
	const epoch = 116444736000000000
	t := ns/100 + epoch
	if ns == 0 || t < 0 {
		return 0
	}
	return uint64(t)
}
