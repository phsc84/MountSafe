package archive

import (
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Times that don't fit into nanoseconds since 1970 come back as they were
// (SF-61).
func TestTimesOutOfRange(t *testing.T) {
	t.Parallel()
	at := func(year int) int64 {
		return (time.Date(year, 2, 3, 4, 5, 6, 700, time.UTC).Unix()+11644473600)*10_000_000 + 7
	}
	for _, ft := range []int64{1, at(1601), at(1676), at(1677), at(1678), at(1969), at(1970), at(2026), at(2261), at(2262), at(2263), at(2500)} {
		back := unixNanoToFiletime(filetimeToUnixNano(ft))
		if got := int64(back.HighDateTime)<<32 | int64(back.LowDateTime); got != ft {
			t.Errorf("%d came back as %d", ft, got)
		}
	}

	src := t.TempDir()
	path := filepath.Join(src, "f.txt")
	mustWrite(t, path, []byte("x"))
	want := at(1601)
	set := windows.Filetime{LowDateTime: uint32(want), HighDateTime: uint32(want >> 32)}
	h, err := openForAttributes(path, windows.FILE_WRITE_ATTRIBUTES)
	if err != nil {
		t.Fatal(err)
	}
	err = windows.SetFileTime(h, &set, nil, &set)
	windows.CloseHandle(h) //nolint:errcheck
	if err != nil {
		t.Fatal(err)
	}
	m, data := build(t, src)
	dest := t.TempDir()
	if err := restore(t, m, data, dest, false); err != nil {
		t.Fatal(err)
	}
	h, err = openForAttributes(filepath.Join(dest, "f.txt"), windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	var created, written windows.Filetime
	if err := windows.GetFileTime(h, &created, nil, &written); err != nil || created != set || written != set {
		t.Errorf("restored with %v and %v instead of %v: %v", created, written, set, err)
	}
}
