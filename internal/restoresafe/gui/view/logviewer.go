package view

import (
	"fmt"
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
)

// LogLine is a line of the log window.
type LogLine struct {
	Text string
	Tone Tone
}

// LogFilter chooses the lines of the log window.
type LogFilter int

const (
	LogAll LogFilter = iota
	LogWarnings
)

// LogLinesOf returns the lines of the log text to show (GUI spec BK-5): as the
// file stores them, without the machine-readable fact lines; WARN and
// ERROR lines are marked. LogWarnings keeps only those, with the lines
// that continue them; when there are none, a line says so.
func LogLinesOf(text string, filter LogFilter) []LogLine {
	var out []LogLine
	keep := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		l, entry := logging.ParseLine(line)
		if entry && l.Severity == logging.SeverityFact {
			keep = false
			continue
		}
		tone := logTone(l.Severity)
		if entry {
			keep = tone == ToneWarning || tone == ToneError
		} else if len(out) > 0 {
			tone = out[len(out)-1].Tone
		}
		if filter == LogWarnings && !keep {
			continue
		}
		out = append(out, LogLine{Text: line, Tone: tone})
	}
	if filter == LogWarnings && len(out) == 0 && strings.TrimSpace(text) != "" {
		out = append(out, LogLine{Text: logNoWarnings, Tone: ToneSecondary})
	}
	return out
}

// logTone returns the tone of a log line of severity.
func logTone(severity string) Tone {
	switch severity {
	case logging.SeverityWarn:
		return ToneWarning
	case logging.SeverityError:
		return ToneError
	}
	return ToneNeutral
}

// LogWindowTitle titles the log window: "Log of today, 09:12
// (2026-09-30_QRS321.log)", or "Log (2026-09-30_QRS321.log)" without the
// run's date.
func LogWindowTitle(when, file string) string {
	if when == "" {
		return fmt.Sprintf(logTitleFile, file)
	}
	return fmt.Sprintf(logTitleOf, when, file)
}

// LogViewer are the labels of the log window's checkbox and button.
type LogViewer struct {
	OnlyWarnings, Open string
}

// LogViewerOf returns the labels of the log window.
func LogViewerOf() LogViewer {
	return LogViewer{OnlyWarnings: logOnlyWarnings, Open: buttonOpenLog}
}

// LogUpdate compares the lines the log window shows with the log's text now
// (GUI spec BR-7): while the run goes on, lines are only added, and added
// are the new ones. When the shown lines aren't the beginning of all any
// more (the log was rewritten when the run ended), rebuilt is set and the
// window shows all anew.
func LogUpdate(shown []LogLine, text string, filter LogFilter) (all, added []LogLine, rebuilt bool) {
	all = LogLinesOf(text, filter)
	if len(all) < len(shown) {
		return all, nil, true
	}
	for i, l := range shown {
		if all[i] != l {
			return all, nil, true
		}
	}
	return all, all[len(shown):], false
}

// LogRunningTitle is the title of a log window that follows a run, with how
// long the run has been going on, so that a run that logs little for
// minutes doesn't look stuck: "Log (….log) · running for 3:05".
func LogRunningTitle(title string, elapsed time.Duration) string {
	s := int(elapsed.Round(time.Second) / time.Second)
	d := fmt.Sprintf("%d:%02d", s/60, s%60)
	if s >= 3600 {
		d = fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf(logTitleRunning, title, d)
}
