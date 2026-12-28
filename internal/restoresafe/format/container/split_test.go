package container

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriterDistributesBytesAcrossParts(t *testing.T) {
	dir := t.TempDir()
	nameFunc := func(seq int) string {
		return filepath.Join(dir, fmt.Sprintf("part-%03d.bin", seq))
	}

	w := NewWriter(nameFunc, 5)
	input := []byte("hello world!")

	n, err := w.Write(input)
	if err != nil {
		t.Fatalf("Write returned error: %v", err)
	}
	if n != len(input) {
		t.Fatalf("expected %d bytes written, got %d", len(input), n)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	paths := w.Paths()
	if len(paths) != 3 {
		t.Fatalf("expected 3 part files, got %d", len(paths))
	}

	var got []byte
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("failed to read part: %v", err)
		}
		got = append(got, data...)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("round-trip mismatch: expected %q, got %q", input, got)
	}
}

func TestWriterRejectsNonPositivePartSize(t *testing.T) {
	w := NewWriter(func(seq int) string {
		return filepath.Join(t.TempDir(), fmt.Sprintf("p-%03d.bin", seq))
	}, 0)

	_, err := w.Write([]byte("x"))
	if err == nil {
		t.Fatal("expected error for non-positive part size, got nil")
	}
	if !strings.Contains(err.Error(), "is invalid: 0 bytes") {
		t.Fatalf("unexpected error: %v", err)
	}
}
