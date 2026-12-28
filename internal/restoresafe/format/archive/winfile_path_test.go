package archive

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/manifest"
)

func TestExtendedPathPrefixesLongAbsolutePaths(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 250)
	for _, c := range []struct{ in, want string }{
		{`C:\short\file.txt`, `C:\short\file.txt`},
		{`relative\` + long, `relative\` + long},
		{`C:\dir\` + long, `\\?\C:\dir\` + long},
		{`C:\dir\.\sub\..\` + long, `\\?\C:\dir\` + long},
		{`\\server\share\` + long, `\\?\UNC\server\share\` + long},
		{`\\?\C:\dir\` + long, `\\?\C:\dir\` + long},
	} {
		if got := extendedPath(c.in); got != c.want {
			t.Errorf("extendedPath(%.40q...) = %.50q..., want %.50q...", c.in, got, c.want)
		}
	}
}

// TestSetAttributesOfALongPath: a path over 260 characters gets its
// attributes like any other.
func TestSetAttributesOfALongPath(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 120), strings.Repeat("e", 120))
	path := filepath.Join(dir, "file.txt")
	mustWrite(t, path, []byte("x"))
	if err := setAttributes(path, manifest.AttrHidden); err != nil {
		t.Fatal(err)
	}
	if meta, err := statBasic(path); err != nil || meta.Attributes&manifest.AttrHidden == 0 {
		t.Fatalf("attributes %+v, %v", meta, err)
	}
}
