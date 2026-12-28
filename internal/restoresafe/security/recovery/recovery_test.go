package recovery

import (
	"bytes"
	"strings"
	"testing"
)

func TestGenerateRecoveryCodeFormatAndRoundTrip(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		code, err := Generate()
		if err != nil {
			t.Fatal(err)
		}
		s := string(code.Display())
		if len(s) != 35 || strings.Count(s, "-") != 5 {
			t.Fatalf("unexpected display form %q", s)
		}
		if seen[s] {
			t.Fatalf("duplicate recovery code %q", s)
		}
		seen[s] = true

		parsed, err := Parse([]byte(s))
		if err != nil || !sameCode(parsed, code) {
			t.Fatalf("round trip of %q failed: %v", s, err)
		}
		if !ValidCheck(code.Check()) || len(code.Secret()) != 25 {
			t.Fatalf("unexpected check/secret for %q", s)
		}
	}
}

func TestParseRecoveryCodeNormalizesInput(t *testing.T) {
	t.Parallel()

	code, _ := Generate()
	s := string(code.Display())
	variants := []string{
		strings.ToLower(s),
		strings.ReplaceAll(s, "-", " "),
		strings.ReplaceAll(s, "-", ""),
		"  " + s + "  ",
	}
	for _, v := range variants {
		if got, err := Parse([]byte(v)); err != nil || !sameCode(got, code) {
			t.Fatalf("variant %q not accepted: %v", v, err)
		}
	}
}

func TestParseRecoveryCodeReadsConfusablesAsDigits(t *testing.T) {
	t.Parallel()

	// A fixed code with both 0 and 1: a random one lacks them in some runs.
	data := []byte("0123456789ABCDEFGHJK01MNP")
	code := Code{data: data, check: recoveryChecksum(data)}
	s := string(code.Display())
	// Crockford decoding: O reads as 0, I and L as 1.
	for _, confusable := range []string{
		strings.NewReplacer("0", "O", "1", "I").Replace(s),
		strings.NewReplacer("0", "o", "1", "l").Replace(s),
	} {
		if got, err := Parse([]byte(confusable)); err != nil || !sameCode(got, code) {
			t.Fatalf("confusable variant %q not accepted: %v", confusable, err)
		}
	}
}

func TestValidCheckRefusesMalformedGroups(t *testing.T) {
	t.Parallel()

	for _, s := range []string{"", "ABCD", "ABCDEF", "ABCDU", "abcde"} {
		if ValidCheck(s) {
			t.Fatalf("ValidCheck(%q) = true", s)
		}
	}
}

func TestParseRecoveryCodeRejectsTyposAndBadInput(t *testing.T) {
	t.Parallel()

	code, _ := Generate()
	s := []byte(string(code.Display()))
	// Change the first data character to a different valid character.
	if s[0] == 'A' {
		s[0] = 'B'
	} else {
		s[0] = 'A'
	}
	if _, err := Parse(s); err == nil || !strings.Contains(err.Error(), "typo") {
		t.Fatalf("expected checksum error, got %v", err)
	}
	if _, err := Parse([]byte("ABCDE-FGHJK")); err == nil || !strings.Contains(err.Error(), "must have 30 characters") {
		t.Fatalf("expected length error, got %v", err)
	}
	if _, err := Parse(append(code.Display()[:34], 'U')); err == nil || !strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("expected invalid-character error, got %v", err)
	}
}

func sameCode(a, b Code) bool { return bytes.Equal(a.data, b.data) && a.check == b.check }

func TestZeroClearsTheCode(t *testing.T) {
	t.Parallel()

	code, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	secret := code.Secret()
	code.Zero()
	if !bytes.Equal(code.data, make([]byte, recoveryDataChars)) {
		t.Fatalf("Zero left %q", code.data)
	}
	if bytes.Equal(secret, code.data) {
		t.Fatal("Secret must return a copy")
	}
}

// The alphabet, the order of the bits, the checksum and the secret are part of
// the frozen backup format (core spec 4.4.2): a code written down for a backup
// of 2.0 must unlock it with every later version. The expected values were
// worked out apart from this package, in PowerShell with .NET's SHA-256:
// the 128 bits of raw as a string of 0 and 1, its first 25 groups of 5 looked
// up in the alphabet; the first 25 bits of
// SHA-256("RestoreSafe recovery code|" || those 25 characters) the same way.
func TestRecoveryCodeKnownAnswer(t *testing.T) {
	t.Parallel()

	raw := []byte{0x7b, 0x2d, 0x91, 0xe4, 0x5c, 0x08, 0xaf, 0x36, 0xd2, 0x6e, 0x13, 0xf7, 0x88, 0x4a, 0xc5, 0x01}
	const (
		display = "FCPS3-S2W12-QKDMK-E2FVR-GJP50-MHRX7"
		secret  = "FCPS3S2W12QKDMKE2FVRGJP50"
		check   = "MHRX7"
	)
	code := fromRandom(raw)
	if got := string(code.Display()); got != display {
		t.Fatalf("Display() = %s, want %s", got, display)
	}
	if got := string(code.Secret()); got != secret {
		t.Fatalf("Secret() = %s, want %s", got, secret)
	}
	if code.Check() != check {
		t.Fatalf("Check() = %s, want %s", code.Check(), check)
	}
	// The last 3 bits of the 16 bytes are not used.
	raw[15] ^= 0x07
	if got := string(fromRandom(raw).Display()); got != display {
		t.Fatalf("the unused bits changed the code to %s", got)
	}
	// The input rules read the code as it is written down, in any spelling.
	parsed, err := Parse([]byte("fcps3 s2wi2 qkdmk e2fvr gjp5o mhrx7"))
	if err != nil {
		t.Fatal(err)
	}
	if string(parsed.Secret()) != secret || parsed.Check() != check {
		t.Fatalf("Parse read %s-%s", parsed.Secret(), parsed.Check())
	}
}
