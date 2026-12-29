package manifest

import (
	"bytes"
	"strings"
	"testing"
)

// A file list whose header is too long for the reader is never written
// (SF-63).
func TestEncodeRefusesAHeaderNobodyCanRead(t *testing.T) {
	t.Parallel()
	encode := func(length int) (*bytes.Buffer, error) {
		var buf bytes.Buffer
		h := Header{SetType: SetTypeFull, ChainID: "ABC123", DirectoryName: "x", Exclude: []string{strings.Repeat("a", length)}}
		return &buf, NewBuilder(h).Encode(&buf)
	}
	empty, err := encode(0)
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(empty.String(), "\n")
	longest := maxLineBytes - 1 - len(header)
	buf, err := encode(longest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(buf); err != nil {
		t.Errorf("a file list that was written can't be read: %v", err)
	}
	if _, err := encode(longest + 1); err == nil || !strings.Contains(err.Error(), "exclude patterns") {
		t.Errorf("a header that nobody can read was written: %v", err)
	}
}
