// Package password refuses new passwords that an attacker tries early
// (docs/SPEC-password.md): digits only, few different characters, or mostly
// common words, names, years, repetitions and rows of keys. A password it
// accepts isn't proven strong. It applies when a password is chosen, never
// when keys are unlocked.
package password

import (
	_ "embed"
	"errors"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Why Check refuses a password. A caller must not log which one it was: the
// log is plaintext and would tell an attacker where to look.
var (
	ErrTooShort   = errors.New("The password is too short.")
	ErrDigitsOnly = errors.New("The password has digits only, and too few of them.")
	ErrGuessable  = errors.New("The password is too easy to guess.")
)

const (
	minDigits    = 20 // PW-2
	minDifferent = 5  // PW-3
	minUnits     = 7  // PW-4

	minWord       = 4
	minRow        = 4
	minRepetition = 3
	yearLength    = 4
)

// Check applies the rules PW-1 to PW-4 to a new password. personal holds
// names an attacker may know, such as the Windows user name and the computer
// name; their parts count as listed words. Check keeps no copy of pw.
func Check(pw []byte, minLength int, personal []string) error {
	if utf8.RuneCount(pw) < minLength {
		return ErrTooShort
	}
	chars := lowerRunes(pw)
	defer clear(chars)
	switch {
	case tooFewDigits(chars):
		return ErrDigitsOnly
	case !hasDifferent(chars, minDifferent), units(chars, personalWords(personal)) < minUnits:
		return ErrGuessable
	}
	return nil
}

// lowerRunes returns the characters of pw in lower case. The caller clears
// them. The capacity is set first: append must not leave a copy behind.
func lowerRunes(pw []byte) []rune {
	chars := make([]rune, 0, utf8.RuneCount(pw))
	for len(pw) > 0 {
		r, size := utf8.DecodeRune(pw)
		chars = append(chars, unicode.ToLower(r))
		pw = pw[size:]
	}
	return chars
}

// tooFewDigits reports whether chars are digits and separators only, with
// fewer than minDigits digits.
func tooFewDigits(chars []rune) bool {
	digits := 0
	for _, r := range chars {
		switch {
		case isDigit(r):
			digits++
		case r != ' ' && r != '-' && r != '.' && r != '/':
			return false
		}
	}
	return digits < minDigits
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// hasDifferent reports whether chars has at least n different characters.
// It compares in place: a map would keep them in memory.
func hasDifferent(chars []rune, n int) bool {
	different := 0
	for i, r := range chars {
		if !slices.Contains(chars[:i], r) {
			different++
		}
		if different >= n {
			return true
		}
	}
	return false
}

// units counts the pieces an attacker guesses at once (SPEC-password 3.1):
// from the left, always the longest one, or else a single character.
func units(chars []rune, personal [][]rune) int {
	n := 0
	for pos := 0; pos < len(chars); n++ {
		rest := chars[pos:]
		pos += max(1,
			longestWord(commonWords(), rest, 0),
			longestWord(personal, rest, 0),
			longestRow(rest),
			longestRepetition(chars, pos),
			year(rest))
	}
	return n
}

// longestWord returns the length of the longest word that chars start with,
// 0 for none. The words are sorted and equal in their first depth
// characters, which chars match already.
func longestWord(words [][]rune, chars []rune, depth int) int {
	best := 0
	if len(words) > 0 && len(words[0]) == depth {
		best = depth
	}
	if len(words) == 0 || depth == len(chars) {
		return best
	}
	typed := chars[depth]
	best = max(best, longestWord(wordsWith(words, depth, typed), chars, depth+1))
	for _, letter := range standsFor(typed) {
		best = max(best, longestWord(wordsWith(words, depth, letter), chars, depth+1))
	}
	return best
}

// wordsWith returns the words that have r at depth.
func wordsWith(words [][]rune, depth int, r rune) [][]rune {
	at := func(word []rune, r rune) int {
		if len(word) == depth {
			return -1 // the word that ends here sorts first
		}
		return int(word[depth]) - int(r)
	}
	from, _ := slices.BinarySearchFunc(words, r, at)
	to, _ := slices.BinarySearchFunc(words, r+1, at)
	return words[from:to]
}

// standsFor returns the letters that r often replaces.
func standsFor(r rune) string {
	switch r {
	case '0':
		return "o"
	case '1', '!':
		return "il"
	case '3', '€':
		return "e"
	case '4', '@':
		return "a"
	case '5', '$':
		return "s"
	case '7':
		return "t"
	case '8':
		return "b"
	}
	return ""
}

// rows are the alphabet, the digits, and the rows of a German and an English
// keyboard.
var rows = [][]rune{
	[]rune("abcdefghijklmnopqrstuvwxyz"),
	[]rune("01234567890"),
	[]rune("qwertzuiopü"),
	[]rune("qwertyuiop"),
	[]rune("asdfghjklöä"),
	[]rune("yxcvbnm"),
	[]rune("zxcvbnm"),
}

// longestRow returns how many characters at the start of chars are
// neighbours in one of the rows, in one direction; 0 below minRow.
func longestRow(chars []rune) int {
	best := 0
	for _, row := range rows {
		for start := range row {
			for _, step := range []int{1, -1} {
				n := 0
				for at := start; n < len(chars) && at >= 0 && at < len(row) && chars[n] == row[at]; at += step {
					n++
				}
				best = max(best, n)
			}
		}
	}
	if best < minRow {
		return 0
	}
	return best
}

// longestRepetition returns how many characters at pos also start at an
// earlier position; the two may overlap. 0 below minRepetition.
func longestRepetition(chars []rune, pos int) int {
	best := 0
	for earlier := range pos {
		n := 0
		for pos+n < len(chars) && chars[earlier+n] == chars[pos+n] {
			n++
		}
		best = max(best, n)
	}
	if best < minRepetition {
		return 0
	}
	return best
}

// year returns yearLength when chars start with a year of 1900 to 2099.
func year(chars []rune) int {
	if len(chars) < yearLength || !isDigit(chars[2]) || !isDigit(chars[3]) {
		return 0
	}
	if (chars[0] == '1' && chars[1] == '9') || (chars[0] == '2' && chars[1] == '0') {
		return yearLength
	}
	return 0
}

//go:embed common.txt
var commonText string

// commonWords returns the word list, sorted. It is read on first use: most
// runs of the program create no keys.
var commonWords = sync.OnceValue(func() [][]rune {
	var words [][]rune
	for line := range strings.Lines(commonText) {
		if word := strings.TrimSpace(line); word != "" && !strings.HasPrefix(word, "#") {
			words = append(words, []rune(word))
		}
	}
	return sortWords(words)
})

// personalWords returns the parts of names that count as listed words
// (SPEC-password 3.3), sorted.
func personalWords(names []string) [][]rune {
	var words [][]rune
	for _, name := range names {
		for _, part := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) }) {
			if word := lowerRunes([]byte(part)); len(word) >= minWord {
				words = append(words, word)
			}
		}
	}
	return sortWords(words)
}

func sortWords(words [][]rune) [][]rune {
	slices.SortFunc(words, slices.Compare[[]rune])
	return words
}
