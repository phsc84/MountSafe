package logging

import (
	"strings"
	"testing"
)

// FuzzParseLine checks the reader of log lines, which every check of the
// window runs on the logs of the backup directory (untrusted input): a line
// it parses is written again by FormatLine to a line that parses the same,
// and a fact it parses has a kind and the line's time.
func FuzzParseLine(f *testing.F) {
	f.Add("[2026-12-04 21:55:13] INFO  - RestoreSafe v2.1.2")
	f.Add("[2026-12-04 21:55:13] WARN  - Wrong password or invalid second factor; attempt 1/3")
	f.Add("[2026-12-04 21:55:13] ERROR -   The restore of [Docs] is INCOMPLETE: C:/r/Docs may contain only part of the backup.")
	f.Add(`[2026-12-04 21:55:13] FACT  - {"kind":"set","result":"ok","set":"Docs_XNT4HW_2026-12-04_DIFF001","bytes":2946}`)
	f.Add(`[2026-12-04 21:55:13] FACT  - {"kind":"backup","result":"ok","seconds":1}`)
	f.Add(`[2026-12-04 21:55:13] FACT  - {"kind":"restore","result":"warnings","set":"Docs_XNT4HW_2026-12-04_FULL","skipped":2,"stale":1}`)
	f.Add(`[2026-03-29 02:30:00] FACT  - {"kind":"verify"}`)
	f.Add("  continued message")
	f.Add("[2026-12-04 21:55:13]")
	f.Fuzz(func(t *testing.T, line string) {
		fact, isFact := parseFact(line)
		l, ok := ParseLine(line)
		if !ok {
			if isFact {
				t.Fatalf("%q is a fact but not a line", line)
			}
			return
		}
		if len(l.Severity) != len(SeverityInfo) || !strings.HasSuffix(line, l.Message) {
			t.Fatalf("%q parsed as severity %q, message %q", line, l.Severity, l.Message)
		}
		again := strings.TrimSuffix(FormatLine(l.Time, l.Severity, l.Message), "\n")
		l2, ok := ParseLine(again)
		if !ok || !l2.Time.Equal(l.Time) || l2.Severity != l.Severity || l2.Message != l.Message {
			t.Fatalf("%q parsed as %+v; written again as %q, which parses as %+v (ok %v)", line, l, again, l2, ok)
		}
		if isFact && (fact.Kind == "" || !fact.Time.Equal(l.Time) || l.Severity != SeverityFact) {
			t.Fatalf("%q parsed as fact %+v from line %+v", line, fact, l)
		}
	})
}
