package password

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func unitsOf(pw string, personal ...string) int {
	return units(lowerRunes([]byte(pw)), personalWords(personal))
}

// The vectors of docs/SPEC-password.md 7.1.
func TestVectors(t *testing.T) {
	t.Parallel()
	for _, v := range []struct {
		pw        string
		minLength int
		units     int
		want      error
	}{
		{"aaaaaaaaaaaa", 12, 2, ErrGuessable},
		{"aabbccddaabbccdd", 12, 9, ErrGuessable},
		{"abcdefghijkl", 12, 1, ErrGuessable},
		{"qwertzuiopas", 12, 3, ErrGuessable},
		{"Password2026!", 12, 3, ErrGuessable},
		{"P@ssw0rd2026!", 12, 3, ErrGuessable},
		{"Passwort1234", 12, 2, ErrGuessable},
		{"SommerWinter2026", 12, 3, ErrGuessable},
		{"RestoreSafe2026", 12, 2, ErrGuessable},
		{"iloveyou iloveyou", 12, 3, ErrGuessable},
		{"Liebe Familie Schatz", 12, 5, ErrGuessable},
		{"739104628157", 12, 12, ErrDigitsOnly},
		{"31.12.1980 24.12.2026", 12, 12, ErrDigitsOnly},
		{"83016457290318465027", 12, 20, nil},
		{"kT9vQ2mXw7Lp", 12, 12, nil},
		{"correct horse battery staple", 12, 18, nil},
		{"umpire deftly gravel oxidize salvage ripple", 12, 33, nil},
		{"Mozartkugel77!", 12, 9, nil},
		{"xk7Qw2Lp", 8, 8, nil},
	} {
		if got := unitsOf(v.pw); got != v.units {
			t.Errorf("%q has %d units, want %d", v.pw, got, v.units)
		}
		if err := Check([]byte(v.pw), v.minLength, nil); !errors.Is(err, v.want) {
			t.Errorf("Check(%q) = %v, want %v", v.pw, err, v.want)
		}
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, pw  string
		minLength int
		want      error
	}{
		{"one character short", "kT9vQ2mXw7L", 12, ErrTooShort},
		{"characters, not bytes", "äöüßkT9", 8, ErrTooShort},
		{"length comes first", "1111", 8, ErrTooShort},
		{"19 digits", "8301645729031846502", 12, ErrDigitsOnly},
		{"19 digits with separators", "830-164.572 903/184-6502", 12, ErrDigitsOnly},
		{"20 digits with separators", "8301-6457-2903-1846-5027", 12, nil},
		{"a letter among the digits", "73910462815x", 12, nil},
		{"4 different characters in two cases", "xKqZXkQzzKxQ", 12, ErrGuessable},
		{"5 different characters", "xkqzvzqkvxzk", 12, nil},
		{"6 units", "xkqzvj2026", 8, nil}, // 7: six characters and the year
		{"one unit fewer", "xkqzv2026", 8, ErrGuessable},
	} {
		if err := Check([]byte(c.pw), c.minLength, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: Check(%q) = %v, want %v", c.name, c.pw, err, c.want)
		}
	}
}

func TestRowsInBothDirections(t *testing.T) {
	t.Parallel()
	for _, row := range rows {
		back := slices.Clone(row)
		slices.Reverse(back)
		for _, r := range [][]rune{row, back} {
			if got := longestRow(r); got != len(r) {
				t.Errorf("%q: %d neighbours, want %d", string(r), got, len(r))
			}
			if got := longestRow(r[:minRow-1]); got != 0 {
				t.Errorf("%q is too short for a row, got %d", string(r[:minRow-1]), got)
			}
		}
	}
}

func TestReplacedCharacters(t *testing.T) {
	t.Parallel()
	for typed, word := range map[string]string{
		"passw0rd": "password", "m1chael": "michael", "m!chael": "michael", "we1come": "welcome", "we!come": "welcome",
		"s3cret": "secret", "s€cret": "secret", "p4ssword": "password", "p@ssword": "password",
		"5ecret": "secret", "$ecret": "secret", "mus7ang": "mustang", "8aseball": "baseball",
	} {
		if unitsOf(word) != 1 {
			t.Fatalf("%q isn't in the list; choose another word", word)
		}
		if got := unitsOf(typed); got != 1 {
			t.Errorf("%q has %d units, want 1 as %q", typed, got, word)
		}
	}
}

func TestRepetitionsAndYears(t *testing.T) {
	t.Parallel()
	for pw, want := range map[string]int{
		"xqzxqz":     4, // three characters, then all of them again
		"xqxq":       4, // two characters are no repetition
		"xqzjxqzjxq": 5, // the repetition overlaps itself
		"1899":       4,
		"1900":       1,
		"2099":       1,
		"2100":       4,
		"20x6":       4,
		"202":        3,
	} {
		if got := unitsOf(pw); got != want {
			t.Errorf("%q has %d units, want %d", pw, got, want)
		}
	}
}

func TestPersonalWords(t *testing.T) {
	t.Parallel()
	const pw = "Xqvjwpkz77"
	without := unitsOf(pw)
	if got := unitsOf(pw, `PC-17\xqvj.wpkz`); got != without-6 {
		t.Errorf("both parts of the name: %d units, want %d", got, without-6)
	}
	if got := unitsOf(pw, "XQV"); got != without {
		t.Errorf("a name of 3 letters changed the units from %d to %d", without, got)
	}
	if got := unitsOf("Österwäl", "ÖSTERWÄL"); got != 1 {
		t.Errorf("a name with umlauts has %d units, want 1", got)
	}
	if Check([]byte("xqvjwpkz-jk"), 8, nil) != nil || !errors.Is(Check([]byte("xqvjwpkz-jk"), 8, []string{"xqvjwpkz"}), ErrGuessable) {
		t.Error("the user name must make the difference")
	}
}

func TestCheckLeavesThePasswordAlone(t *testing.T) {
	t.Parallel()
	pw := []byte("P@ssw0rd2026!")
	if Check(pw, 12, nil) == nil || string(pw) != "P@ssw0rd2026!" {
		t.Fatalf("Check changed the password to %q", pw)
	}
}

// SPEC-password 3.2: lower case, sorted, at least 4 letters, the source and
// its licence at the top.
func TestWordList(t *testing.T) {
	t.Parallel()
	var words []string
	for line := range strings.Lines(commonText) {
		if line = strings.TrimSuffix(line, "\n"); !strings.HasPrefix(line, "#") {
			words = append(words, line)
		}
	}
	if len(words) != 8338 || len(commonWords()) != len(words) {
		t.Fatalf("%d words, %d read; the first version has 8338", len(words), len(commonWords()))
	}
	for i, w := range words {
		if parts := personalWords([]string{w}); len(parts) != 1 || string(parts[0]) != w {
			t.Errorf("%q isn't one word of at least %d letters in lower case", w, minWord)
		}
		if i > 0 && words[i-1] >= w {
			t.Errorf("%q isn't sorted after %q", w, words[i-1])
		}
	}
	head, _, _ := strings.Cut(commonText, "\naaaa\n")
	for _, s := range []string{"SecLists", "fetched 2026-12-22", "MIT License", "Copyright (c)"} {
		if !strings.Contains(head, s) {
			t.Errorf("the head of the list doesn't name %q", s)
		}
	}
}

// The licence in the head of the word list, without the comment signs, is in
// the list of third-party code of a release.
func TestWordListLicence(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "THIRD_PARTY_LICENSES"))
	if err != nil {
		t.Fatal(err)
	}
	var licence []string
	for line := range strings.Lines(commonText) {
		text, comment := strings.CutPrefix(line, "#")
		if !comment {
			break
		}
		if text = strings.TrimSpace(text); text == "MIT License" || licence != nil {
			licence = append(licence, text)
		}
	}
	s := strings.TrimSpace(strings.Join(licence, "\n"))
	if s == "" || !strings.Contains(strings.ReplaceAll(string(b), "\r\n", "\n"), s) {
		t.Error("the licence of the word list isn't in THIRD_PARTY_LICENSES")
	}
}
