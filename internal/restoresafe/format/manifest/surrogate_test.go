package manifest

import (
	"bytes"
	"testing"
)

// loneSurrogate is how Go returns a Windows file name with half of a
// surrogate pair, such as an emoji that a program cut in two (WTF-8).
const loneSurrogate = "photo \xed\xa0\xbd.jpg"

// JSON can't hold such a name: encoding it changes it, and the TAR entry,
// which keeps it, then no longer matches the file list. The backup leaves
// the file out, and Encode refuses it should it get that far.
func TestLoneSurrogateIsNeverWritten(t *testing.T) {
	t.Parallel()

	if CheckWindowsName(loneSurrogate) == nil {
		t.Error("CheckWindowsName accepts a lone surrogate")
	}
	b := NewBuilder(Header{SetType: SetTypeFull, ChainID: "ABC123", DirectoryName: "d"})
	b.Add(Entry{Path: loneSurrogate, Type: TypeSkipped, Reason: "x"})
	var buf bytes.Buffer
	if err := b.Encode(&buf); err == nil {
		m, err := Decode(&buf)
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("Encode changed the name %q to %q", loneSurrogate, m.Entries[0].Path)
	}
}
