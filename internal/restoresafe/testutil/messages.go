package testutil

import (
	"regexp"
	"strings"
	"testing"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

var (
	// slashPath is a Windows path written with slashes, apart from the
	// examples a remedy gives for config.yaml.
	slashPath = regexp.MustCompile(`(^|[\s"(])[A-Za-z]:/`)
	// apiName is a function of Windows or Go that failed, as os errors name
	// it at their beginning.
	apiName = regexp.MustCompile(`\b(CreateFile|GetFileAttributes\w*|FindFirstFile|WebAuthN\w+|SetupDi\w+|HRESULT|open|mkdir|rename|remove|stat|lstat|read|write) ?([A-Za-z]:|\\\\|0x)`)
)

// CheckMessage fails t when the message of err, as the window shows it,
// breaks a rule of CONTRIBUTING section 6: a path in another than the
// Windows form or twice, the name of a function, or a chain of failures.
func CheckMessage(t testing.TB, err error) {
	t.Helper()
	if err == nil {
		return
	}
	text, remedy := problem.Split(err)
	for _, bad := range []string{`:\\`, "%!", "Remedy:", "Failed to", "TAR", "manifest:"} {
		if strings.Contains(text, bad) {
			t.Errorf("message %q contains %q", text, bad)
		}
	}
	if strings.Count(strings.ToLower(text), "failed") > 1 {
		t.Errorf("message %q fails twice", text)
	}
	if m := slashPath.FindString(text); m != "" {
		t.Errorf("message %q has a path with slashes", text)
	}
	if m := apiName.FindString(text); m != "" {
		t.Errorf("message %q names a function: %q", text, m)
	}
	for _, word := range strings.Fields(text) {
		if word = strings.Trim(word, ".:,()"); strings.Contains(word, `:\`) && strings.Count(text, word) > 1 {
			t.Errorf("message %q has a path twice: %s", text, word)
		}
	}
	if strings.Contains(remedy, "Remedy:") {
		t.Errorf("remedy %q", remedy)
	}
}
