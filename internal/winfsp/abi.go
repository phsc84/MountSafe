//go:build windows

package winfsp

// The structures of winfsp/fsctl.h and winfsp/winfsp.h, version 2.2, for
// 64-bit Windows. TestLayout compares their sizes with those WinFsp asserts.

const (
	statusSuccess            = 0
	statusEndOfFile          = 0xC0000011
	statusObjectNameNotFound = 0xC0000034
	statusObjectPathNotFound = 0xC000003A
	statusBufferOverflow     = 0x80000005
	statusInvalidParameter   = 0xC000000D
	statusNotADirectory      = 0xC0000103
	statusFileIsADirectory   = 0xC00000BA
	statusDeviceDataError    = 0xC000009C // "Data error (cyclic redundancy check)"
	statusMediaWriteProtect  = 0xC00000A2
	statusNoSuchDevice       = 0xC000000E
	statusObjectNameTaken    = 0xC0000035
)

// Bits of volumeParams.Flags.
const (
	flagCasePreservedNames     = 1 << 1
	flagUnicodeOnDisk          = 1 << 2
	flagPersistentAcls         = 1 << 3
	flagReadOnlyVolume         = 1 << 9
	flagFlushAndPurgeOnCleanup = 1 << 14
)

const infinite = 0xFFFFFFFF

// volumeParams is FSP_FSCTL_VOLUME_PARAMS.
type volumeParams struct {
	Version                  uint16
	SectorSize               uint16
	SectorsPerAllocationUnit uint16
	MaxComponentLength       uint16
	VolumeCreationTime       uint64
	VolumeSerialNumber       uint32
	TransactTimeout          uint32
	IrpTimeout               uint32
	IrpCapacity              uint32
	FileInfoTimeout          uint32
	Flags                    uint32
	Prefix                   [192]uint16
	FileSystemName           [16]uint16
	AdditionalFlags          uint32
	VolumeInfoTimeout        uint32
	DirInfoTimeout           uint32
	SecurityTimeout          uint32
	StreamInfoTimeout        uint32
	EaTimeout                uint32
	FsextControlCode         uint32
	Reserved32               [1]uint32
	Reserved64               [2]uint64
}

// volumeInfo is FSP_FSCTL_VOLUME_INFO.
type volumeInfo struct {
	TotalSize         uint64
	FreeSize          uint64
	VolumeLabelLength uint16
	VolumeLabel       [32]uint16
}

// fileInfo is FSP_FSCTL_FILE_INFO.
type fileInfo struct {
	FileAttributes uint32
	ReparseTag     uint32
	AllocationSize uint64
	FileSize       uint64
	CreationTime   uint64
	LastAccessTime uint64
	LastWriteTime  uint64
	ChangeTime     uint64
	IndexNumber    uint64
	HardLinks      uint32
	EaSize         uint32
}

// openFileInfo is FSP_FSCTL_OPEN_FILE_INFO, which Open receives in place of
// a fileInfo.
type openFileInfo struct {
	Info               fileInfo
	NormalizedName     *uint16
	NormalizedNameSize uint16
}

// dirInfoHeader is the fixed part of FSP_FSCTL_DIR_INFO; the name follows.
type dirInfoHeader struct {
	Size    uint16
	Info    fileInfo
	Padding [24]byte
}

// dirInfo is an FSP_FSCTL_DIR_INFO with room for the longest name.
type dirInfo struct {
	dirInfoHeader
	Name [255]uint16
}

// operations is FSP_FILE_SYSTEM_INTERFACE: 64 function pointers, of which
// a read-only drive needs few. The others stay zero, and WinFsp then
// refuses the request.
type operations struct {
	GetVolumeInfo      uintptr
	SetVolumeLabel     uintptr
	GetSecurityByName  uintptr
	Create             uintptr
	Open               uintptr
	Overwrite          uintptr
	Cleanup            uintptr
	Close              uintptr
	Read               uintptr
	Write              uintptr
	Flush              uintptr
	GetFileInfo        uintptr
	SetBasicInfo       uintptr
	SetFileSize        uintptr
	CanDelete          uintptr
	Rename             uintptr
	GetSecurity        uintptr
	SetSecurity        uintptr
	ReadDirectory      uintptr
	ResolveReparse     uintptr
	GetReparsePoint    uintptr
	SetReparsePoint    uintptr
	DeleteReparsePoint uintptr
	GetStreamInfo      uintptr
	GetDirInfoByName   uintptr
	Control            uintptr
	SetDelete          uintptr
	CreateEx           uintptr
	OverwriteEx        uintptr
	GetEa              uintptr
	SetEa              uintptr
	Obsolete0          uintptr
	DispatcherStopped  uintptr
	Reserved           [31]uintptr
}
