package password

import (
	"testing"
	"unicode/utf8"
)

// FuzzCheck checks that any bytes are judged without a panic, and that a
// password never has more units than characters.
func FuzzCheck(f *testing.F) {
	f.Add([]byte("P@ssw0rd2026!"), "phil")
	f.Add([]byte("\xff\xed\xa0\xbd"), "")
	f.Add([]byte("aaaaaaaaaaaaaaaa"), "aaaa aaaa")
	f.Fuzz(func(t *testing.T, pw []byte, name string) {
		_ = Check(pw, 1, []string{name})
		chars := utf8.RuneCount(pw)
		if n := units(lowerRunes(pw), personalWords([]string{name})); n > chars || (chars > 0 && n == 0) {
			t.Fatalf("%q has %d units, but %d characters", pw, n, chars)
		}
	})
}
