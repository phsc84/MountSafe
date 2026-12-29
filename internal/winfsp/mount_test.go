//go:build windows

package winfsp

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestLayout compares the structures with the sizes winfsp/fsctl.h asserts.
func TestLayout(t *testing.T) {
	for name, s := range map[string][2]uintptr{
		"FSP_FSCTL_VOLUME_PARAMS":   {unsafe.Sizeof(volumeParams{}), 504},
		"V0 of the volume params":   {unsafe.Offsetof(volumeParams{}.AdditionalFlags), 456},
		"FSP_FSCTL_VOLUME_INFO":     {unsafe.Sizeof(volumeInfo{}), 88},
		"FSP_FSCTL_FILE_INFO":       {unsafe.Sizeof(fileInfo{}), 72},
		"FSP_FSCTL_DIR_INFO":        {unsafe.Sizeof(dirInfoHeader{}), 104},
		"the name in a DIR_INFO":    {unsafe.Offsetof(dirInfo{}.Name), 104},
		"FSP_FILE_SYSTEM_INTERFACE": {unsafe.Sizeof(operations{}), 64 * 8},
	} {
		if s[0] != s[1] {
			t.Errorf("%s: %d bytes, want %d", name, s[0], s[1])
		}
	}
}

func TestVersion(t *testing.T) {
	for v, ok := range map[uint32]bool{0x0002_0002: true, 0x0002_0003: true, 0x0003_0000: true, 0x0002_0001: false, 0x0001_000C: false} {
		if err := checkVersion(v); (err == nil) != ok {
			t.Errorf("version %#x: %v", v, err)
		}
	}
	var old *ErrOutdated
	if err := checkVersion(0x0002_0001); !errors.As(err, &old) || !strings.Contains(err.Error(), "2.1") {
		t.Errorf("version 2.1: %v", err)
	}
}

func mount(t *testing.T, fs FS) (*Drive, string) {
	t.Helper()
	needWinFsp(t)
	d, err := Mount(fs, freeLetter(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, d.Letter() + `\`
}

func sample() (*fakeFS, map[string][]byte) {
	fs := newFakeFS()
	files := map[string][]byte{}
	r := rand.New(rand.NewPCG(1, 2))
	add := func(path string, size int) {
		content := make([]byte, size)
		for i := range content {
			content[i] = byte(r.Uint32())
		}
		fs.add(path, content, false)
		files[path] = content
	}
	fs.add(`\Documents`, nil, true)
	fs.add(`\Documents\Empty folder`, nil, true)
	add(`\Documents\Größe – 日本 😀.txt`, 5000)
	add(`\Documents\empty.txt`, 0)
	add(`\Documents\big.bin`, 9<<20+17)
	fs.add(`\Many`, nil, true)
	for i := range 3000 {
		add(fmt.Sprintf(`\Many\File %04d with a rather long name.dat`, i), i%700)
	}
	return fs, files
}

func TestBrowseAndRead(t *testing.T) {
	fs, files := sample()
	hidden := fs.Lookup(`\Documents\empty.txt`).(*fakeNode)
	hidden.info.Attributes = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_READONLY
	d, root := mount(t, fs)

	seen := 0
	err := filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		seen++
		if e.IsDir() || seen > 300 { // the virus scanner looks at each file read: enough is enough
			return nil
		}
		want, ok := files[p[2:]]
		if !ok {
			t.Errorf("%s isn't in the file system", p)
			return nil
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: other content (%v)", p, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != len(fs.nodes) {
		t.Errorf("the walk found %d entries, want %d", seen, len(fs.nodes))
	}

	fi, err := os.Stat(root + `documents\EMPTY.TXT`)
	if err != nil {
		t.Fatalf("another case: %v", err)
	}
	if !fi.ModTime().Equal(time.Unix(0, 1_700_000_000_123_456_700)) || fi.Mode()&0o200 != 0 {
		t.Errorf("time %v, mode %v", fi.ModTime(), fi.Mode())
	}
	if final, err := filepath.EvalSymlinks(root + `documents\BIG.bin`); err != nil || final != root+`Documents\big.bin` {
		t.Errorf("the name in its original case: %q, %v", final, err)
	}

	var label [64]uint16
	if err := windows.GetVolumeInformation(windows.StringToUTF16Ptr(root), &label[0], 64, nil, nil, nil, nil, 0); err != nil || windows.UTF16ToString(label[:]) != "Trial" {
		t.Errorf("label %q, %v", windows.UTF16ToString(label[:]), err)
	}

	f, err := os.Open(root + `Documents\big.bin`)
	if err != nil {
		t.Fatal(err)
	}
	if open := d.OpenFiles(); len(open) != 1 || open[0] != `\Documents\big.bin` {
		t.Errorf("open files: %v", open)
	}
	f.Close()
	if open := d.OpenFiles(); len(open) != 0 {
		t.Errorf("open files after closing: %v", open)
	}
}

func TestMissingNames(t *testing.T) {
	fs, _ := sample()
	_, root := mount(t, fs)
	for path, want := range map[string]error{
		`nothing.txt`:                windows.ERROR_FILE_NOT_FOUND,
		`Documents\nothing.txt`:      windows.ERROR_FILE_NOT_FOUND,
		`nowhere\nothing.txt`:        windows.ERROR_PATH_NOT_FOUND,
		`Documents\empty.txt\in.txt`: windows.ERROR_PATH_NOT_FOUND,
	} {
		if _, err := os.Stat(root + path); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}
}

// TestReadOnly: nothing on the drive can be made, changed, renamed or
// deleted, and nothing happens to it by trying.
func TestReadOnly(t *testing.T) {
	fs, files := sample()
	_, root := mount(t, fs)
	file, dir := root+`Documents\big.bin`, root+`Documents`
	open := func(flag int) error {
		f, err := os.OpenFile(file, flag, 0o600)
		if err == nil {
			f.Close()
		}
		return err
	}
	for name, err := range map[string]error{
		"create a file":     os.WriteFile(root+"new.txt", []byte("x"), 0o600),
		"create in folder":  os.WriteFile(dir+`\new.txt`, []byte("x"), 0o600),
		"create a folder":   os.Mkdir(root+"new", 0o700),
		"open to write":     open(os.O_WRONLY),
		"open to change":    open(os.O_RDWR),
		"append":            open(os.O_WRONLY | os.O_APPEND),
		"truncate":          os.Truncate(file, 0),
		"overwrite":         os.WriteFile(file, []byte("x"), 0o600),
		"rename":            os.Rename(file, dir+`\other.bin`),
		"rename a folder":   os.Rename(dir, root+"Other"),
		"move out":          os.Rename(file, filepath.Join(t.TempDir(), "x")),
		"delete":            os.Remove(file),
		"delete a folder":   os.Remove(dir + `\Empty folder`),
		"change the times":  os.Chtimes(file, time.Now(), time.Now()),
		"change attributes": os.Chmod(file, 0o400),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		} else {
			t.Logf("%s: %v", name, err)
		}
	}
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, files[`\Documents\big.bin`]) {
		t.Errorf("the file changed: %v", err)
	}
}

func TestDamagedFileGivesAnError(t *testing.T) {
	fs, files := sample()
	fs.Lookup(`\Documents\big.bin`).(*fakeNode).broken = true
	_, root := mount(t, fs)
	if _, err := os.ReadFile(root + `Documents\big.bin`); !errors.Is(err, windows.ERROR_CRC) {
		t.Errorf("a damaged file: %v, want %v", err, windows.ERROR_CRC)
	}
	name := `\Documents\Größe – 日本 😀.txt`
	if got, err := os.ReadFile(root + name[1:]); err != nil || !bytes.Equal(got, files[name]) {
		t.Errorf("another file: %v", err)
	}
}

func TestLetterInUse(t *testing.T) {
	fs, _ := sample()
	d, _ := mount(t, fs)
	if second, err := Mount(newFakeFS(), d.Letter()); !errors.Is(err, ErrLetterTaken) {
		if err == nil {
			second.Close()
		}
		t.Errorf("the same letter again: %v", err)
	}
}

// TestLetterTaken asks before WinFsp does: where WinFsp accepts a taken
// letter, its drive hides C: from all other tests.
func TestLetterTaken(t *testing.T) {
	if taken, err := letterTaken("C:"); !taken || err != nil {
		t.Fatalf("C: is taken: %v, %v", taken, err)
	}
	for _, bad := range []string{"", "C", "c:", `C:\`, "1:"} {
		if _, err := letterTaken(bad); err == nil {
			t.Errorf("%q counts as a drive letter", bad)
		}
	}
	needWinFsp(t)
	if second, err := Mount(newFakeFS(), "C:"); !errors.Is(err, ErrLetterTaken) {
		if err == nil {
			second.Close()
		}
		t.Errorf("C: again: %v", err)
	}
}

func TestCloseRemovesTheDrive(t *testing.T) {
	fs, _ := sample()
	d, root := mount(t, fs)
	f, err := os.Open(root + `Documents\big.bin`)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d.Close()
	d.Close() // twice is allowed
	if _, err := os.Stat(root); err == nil {
		t.Error("the drive is still there")
	}
	if _, err := f.ReadAt(make([]byte, 10), 0); err == nil {
		t.Error("a file that was open can still be read")
	}
	select {
	case <-d.Lost:
		t.Error("a normal end counts as lost")
	default:
	}
}

// TestOnlyThisUser: the permissions name the current user and nobody else.
func TestOnlyThisUser(t *testing.T) {
	fs, _ := sample()
	_, root := mount(t, fs)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	want, err := windows.SecurityDescriptorFromString("D:P(A;;0x1200a9;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, root + "Documents", root + `Documents\big.bin`} {
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		// Both as Windows writes them: it shortens the SIDs of some users.
		if text := sd.String(); !strings.HasSuffix(text, want.String()) {
			t.Errorf("%s: %s, want %s", p, text, want)
		}
	}
}

// TestManyReaders is the trial of MT-1: 20 readers at once, for
// MOUNTSAFE_STRESS (such as "10m"), else for 5 seconds.
func TestManyReaders(t *testing.T) {
	fs, files := sample()
	_, root := mount(t, fs)
	long := 5 * time.Second
	if s := os.Getenv("MOUNTSAFE_STRESS"); s != "" {
		var err error
		if long, err = time.ParseDuration(s); err != nil {
			t.Fatal(err)
		}
	}
	big := files[`\Documents\big.bin`]
	bigSum := sha256.Sum256(big)
	end := time.Now().Add(long)
	var wg sync.WaitGroup
	var mu sync.Mutex
	reads := 0
	for i := range 20 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(uint64(i), 7))
			buf := make([]byte, 300_000)
			n := 0
			defer func() { mu.Lock(); reads += n; mu.Unlock() }()
			for ; time.Now().Before(end); n++ {
				f, err := os.Open(root + `Documents\big.bin`)
				if err != nil {
					t.Error(err)
					return
				}
				switch i % 4 {
				case 0:
					h := sha256.New()
					if _, err := io.Copy(h, f); err != nil || [32]byte(h.Sum(nil)) != bigSum {
						t.Errorf("the whole file: %v", err)
					}
				case 1:
					if es, err := os.ReadDir(root + "Many"); err != nil || len(es) != 3000 {
						t.Errorf("%d entries, %v", len(es), err)
					}
				default:
					off := r.IntN(len(big))
					c, err := f.ReadAt(buf, int64(off))
					if err != nil && !errors.Is(err, io.EOF) || !bytes.Equal(buf[:c], big[off:min(off+len(buf), len(big))]) {
						t.Errorf("at %d: %v", off, err)
					}
				}
				f.Close()
				if t.Failed() {
					return
				}
			}
		})
	}
	wg.Wait()
	t.Logf("%d rounds in %v", reads, long)
}

// TestKilled: when the program is killed, the drive is gone.
func TestKilled(t *testing.T) {
	if letter := os.Getenv("MOUNTSAFE_CHILD"); letter != "" {
		fs, _ := sample()
		if _, err := Mount(fs, letter); err != nil {
			t.Fatal(err)
		}
		fmt.Println("mounted")
		time.Sleep(time.Minute)
		return
	}
	needWinFsp(t)
	letter := freeLetter(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestKilled$", "-test.v")
	cmd.Env = append(os.Environ(), "MOUNTSAFE_CHILD="+letter)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wait := func(there bool) bool {
		for range 100 {
			if _, err := os.Stat(letter + `\Documents`); (err == nil) == there {
				return true
			}
			time.Sleep(100 * time.Millisecond)
		}
		return false
	}
	if !wait(true) {
		cmd.Process.Kill() //nolint:errcheck
		t.Fatal("the drive didn't appear")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait() //nolint:errcheck // it was killed
	if !wait(false) {
		t.Error("the drive is still there")
	}
	d, err := Mount(newFakeFS(), letter)
	if err != nil {
		t.Fatalf("the letter can't be used again: %v", err)
	}
	d.Close()
}
