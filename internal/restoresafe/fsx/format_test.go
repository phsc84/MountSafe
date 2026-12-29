package fsx

import "testing"

func TestFormatBytesBinary(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   uint64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.00 KB"},
		{1536, "1.50 KB"},
		{1024 * 1024, "1.00 MB"},
		{3 * 1024 * 1024 * 1024, "3.00 GB"},
	}

	for _, tc := range cases {
		if got := FormatBytesBinary(tc.in); got != tc.want {
			t.Fatalf("FormatBytesBinary(%d): expected %q, got %q", tc.in, tc.want, got)
		}
	}
}

func TestInsufficientBackupSpace(t *testing.T) {
	t.Parallel()

	got := InsufficientBackupSpace(2*1024*1024, 512*1024).Error()
	want := "Not enough free space for the backup: 2.00 MB needed, 512.00 KB free. Remedy: Free up space, or choose another backup directory."
	if got != want {
		t.Fatalf("unexpected message: got %q want %q", got, want)
	}
}

func TestInsufficientRestoreSpace(t *testing.T) {
	t.Parallel()

	got := InsufficientRestoreSpace(2*1024*1024, 512*1024).Error()
	want := "Not enough free space for the restore: 2.00 MB needed, 512.00 KB free. Remedy: Free up space, or choose another destination."
	if got != want {
		t.Fatalf("unexpected message: got %q want %q", got, want)
	}
}

func TestIsSpaceInsufficient(t *testing.T) {
	t.Parallel()

	if !IsSpaceInsufficient(200, 100) {
		t.Fatal("expected insufficient-space predicate to be true")
	}
	if IsSpaceInsufficient(100, 100) {
		t.Fatal("did not expect insufficient-space predicate when estimate equals free bytes")
	}
	if IsSpaceInsufficient(0, 100) {
		t.Fatal("did not expect insufficient-space predicate for zero estimate")
	}
}
