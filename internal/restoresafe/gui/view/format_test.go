package view

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

func TestSize(t *testing.T) {
	t.Parallel()
	for bytes, want := range map[int64]string{
		0: "0 B", 512: "512 B", 1023: "1023 B", 1024: "1.0 KB", 1536: "1.5 KB",
		10 * 1024: "10 KB", 1288490188: "1.2 GB", 38 << 30: "38 GB", 9_999 << 20: "9.8 GB", -5: "0 B",
	} {
		if got := Size(bytes); got != want {
			t.Errorf("Size(%d) = %q, want %q", bytes, got, want)
		}
	}
}

func TestCount(t *testing.T) {
	t.Parallel()
	for n, want := range map[int]string{0: "0", 999: "999", 1240: "1,240", 1234567: "1,234,567"} {
		if got := Count(n); got != want {
			t.Errorf("Count(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestWhenAndDay(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		t         time.Time
		when, day string
		shortDay  string
	}{
		{time.Date(2026, 9, 30, 9, 12, 0, 0, time.Local), "today, 09:12", "today", "30 Sep"},
		{time.Date(2026, 9, 29, 23, 59, 0, 0, time.Local), "yesterday, 23:59", "yesterday", "29 Sep"},
		{time.Date(2026, 9, 27, 20, 5, 0, 0, time.Local), "Sun 27 Sep, 20:05", "Sun 27 Sep", "27 Sep"},
		{time.Date(2025, 12, 31, 17, 45, 0, 0, time.Local), "Wed 31 Dec 2025, 17:45", "Wed 31 Dec 2025", "31 Dec 2025"},
	} {
		if got := When(tc.t, now); got != tc.when {
			t.Errorf("When(%v) = %q, want %q", tc.t, got, tc.when)
		}
		if got := Day(tc.t, now); got != tc.day {
			t.Errorf("Day(%v) = %q, want %q", tc.t, got, tc.day)
		}
		if got := ShortDay(tc.t, now); got != tc.shortDay {
			t.Errorf("ShortDay(%v) = %q, want %q", tc.t, got, tc.shortDay)
		}
	}
	// Across midnight, a backup of 23:59 is yesterday's even a minute later.
	if got := Day(time.Date(2026, 9, 29, 23, 59, 0, 0, time.Local), time.Date(2026, 9, 30, 0, 0, 30, 0, time.Local)); got != "yesterday" {
		t.Errorf("across midnight: %q", got)
	}
}

func TestDuration(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		10 * time.Second: "less than a minute", 40 * time.Second: "1 min", 4 * time.Minute: "4 min",
		52*time.Minute + 20*time.Second: "52 min", time.Hour: "1 h", 65 * time.Minute: "1 h 5 min",
	} {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestSmallHelpers(t *testing.T) {
	t.Parallel()
	if KeyTip("") != "" || KeyTip("recovery_code") != "config.yaml: recovery_code" {
		t.Fatal("KeyTip")
	}
	if Exact(time.Time{}) != "" {
		t.Fatal("Exact of the zero time")
	}
	err := problem.New("Config file has a setting that is no longer used: 'yubikey_spare' (line 4).").WithRemedyOnOwnLine("Remove the line.")
	if got := ErrorText(err); !strings.Contains(got, "no longer used") || !strings.Contains(got, "Remove the line.") || strings.Contains(got, "Remedy:") {
		t.Fatalf("ErrorText = %q", got)
	}
	h := ReloadErrorHero(err)
	if h.Tone != ToneError || h.Title != heroReloadTitle || !strings.Contains(h.Line, "Remove the line.") || h.Primary.Action != ActionEditConfig {
		t.Fatalf("ReloadErrorHero = %+v", h)
	}
}

// OV-3
func TestFitPath(t *testing.T) {
	t.Parallel()
	runes := func(s string) int32 { return int32(utf8.RuneCountInString(s)) }
	const long = `M:\My super long path\backup folder`
	for _, c := range []struct {
		path         string
		width        int32
		parent, name string
	}{
		{`C:\dev`, 6, `C:\`, "dev"},
		{long, 50, `M:\My super long path\`, "backup folder"},
		{long, 30, `M:\My super lon…\`, "backup folder"},
		{long, 21, `M:\My…\`, "backup folder"}, // no space before the ellipsis
		{long, 15, `…\`, "backup folder"},
		{long, 14, "", "backup folder"},
		{`\\NAS\Share\Größe\Bücher`, 16, `\\NAS\Sh…\`, "Bücher"},
		{`D:\`, 2, "", `D:\`},
		{`\\NAS\Share`, 5, "", `\\NAS\Share`},
	} {
		parent, name := FitPath(c.path, c.width, runes)
		if parent != c.parent || name != c.name {
			t.Errorf("FitPath(%q, %d) = %q, %q, want %q, %q", c.path, c.width, parent, name, c.parent, c.name)
		}
	}
}
