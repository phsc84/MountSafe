// Package logging writes the log file of a backup run, and reads the facts of
// a run back from its log (facts.go).
package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/buildinfo"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Level represents the log verbosity.
type Level int

const (
	LevelInfo  Level = 0
	LevelDebug Level = 1
)

// Logger writes structured log entries to a log file. Its methods take a nil
// *Logger, which drops every line.
type Logger struct {
	level        Level
	file         *os.File
	originalPath string // The path the user wanted (may be on network drive)
	actualPath   string // The temp file this logger writes to; Close appends it to originalPath
	writeErr     error  // the first line that could not be written to the file
	closed       bool
	mu           sync.Mutex
}

// FileError is a problem with the log file itself, which Close returns:
// lines that could not be written, or the run's lines left in the temp file
// because they could not be added to the log file.
type FileError struct {
	Err error
	// Kept is the temp file that holds the run's lines, "" when the log
	// file has them.
	Kept string
}

func (e *FileError) Error() string { return e.Err.Error() }

func (e *FileError) Unwrap() error { return e.Err }

func parseLogLevel(levelStr string) Level {
	if levelStr == "debug" {
		return LevelDebug
	}
	return LevelInfo
}

// NewLogger creates a Logger writing to logPath.
// The lines go to a temp file of this logger's own, so writing never waits for
// a network drive; Close appends them to logPath. Two runs that log to the
// same file at once (a restore and a verification of one backup run) thus
// each add their own lines.
func NewLogger(logPath string, levelStr string) (*Logger, error) {
	lvl := parseLogLevel(levelStr)

	_, statErr := os.Stat(logPath)
	logExists := statErr == nil

	f, err := os.CreateTemp("", "restoresafe-*-"+filepath.Base(logPath))
	if err != nil {
		return nil, problem.Errorf("The log can't be created in the TEMP folder: %w.", err).WithRemedy("Check that the folder of the TEMP variable exists and that you may write to it.")
	}

	logger := &Logger{level: lvl, file: f, originalPath: logPath, actualPath: f.Name()}

	// Record the RestoreSafe version as the first line of a freshly created
	// log. Later restore/verify runs reuse and append to the same log, leaving
	// this first line intact, so a backup's log identifies the version that created it.
	if !logExists {
		logger.Info("RestoreSafe v%s", buildinfo.Version)
	}

	return logger, nil
}

// LivePath returns the file in TEMP that holds the run's lines until Close
// appends them to the log file: what a frontend shows while the run lasts.
// "" for a logger without a file.
func (l *Logger) LivePath() string {
	if l == nil {
		return ""
	}
	return l.actualPath
}

// HasFile reports whether the logger writes a log file; a nil logger, the
// logger of a run whose log file could not be opened, does not.
func (l *Logger) HasFile() bool {
	return l != nil
}

// Close flushes and closes the temp file, then appends its lines to the log
// file, which it creates if needed. It returns a *FileError when lines are
// missing from the log file: lines that could not be written, or all of
// them when the append failed; the temp file is then kept, as the only copy.
// Calls after the first return nil.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true

	if l.file != nil {
		// A failed sync shows in the read or the append below.
		_ = l.file.Sync()
		l.file.Close()
		l.file = nil
	}

	if l.actualPath != "" && l.originalPath != "" {
		data, err := os.ReadFile(l.actualPath)
		if err != nil {
			return &FileError{Err: problem.Errorf("The log in the TEMP folder can't be read: %w.", err).WithRemedy("Check that you may read the folder of the TEMP variable."), Kept: l.actualPath}
		}
		if err := fsx.AppendFile(l.originalPath, data); err != nil {
			return &FileError{Err: problem.Errorf("The log can't be written to %s: %w.", problem.Path(l.originalPath), err).WithRemedy("Check that you may write to the backup directory."), Kept: l.actualPath}
		}
		_ = os.Remove(l.actualPath)
	}
	if l.writeErr != nil {
		return &FileError{Err: problem.Errorf("Some lines are missing in the log: %w.", l.writeErr).WithRemedy("Check the free space of the TEMP folder and that you may write to it.")}
	}
	return nil
}

// Info logs an informational message.
func (l *Logger) Info(format string, args ...any) {
	l.write(SeverityInfo, format, args...)
}

// Debug logs a debug message (only written at LevelDebug).
func (l *Logger) Debug(format string, args ...any) {
	if l.DebugEnabled() {
		l.write(SeverityDebug, format, args...)
	}
}

// DebugEnabled reports whether debug messages are written, so that callers
// can skip collecting what only a debug log shows.
func (l *Logger) DebugEnabled() bool {
	return l != nil && l.level >= LevelDebug
}

// Warn logs a warning message.
func (l *Logger) Warn(format string, args ...any) {
	l.write(SeverityWarn, format, args...)
}

// Error logs a failure: what the user asked for did not happen (a run, a
// set, a verification). A run that completed with something to look at
// logs warnings instead.
func (l *Logger) Error(format string, args ...any) {
	l.write(SeverityError, format, args...)
}

func (l *Logger) write(severity, format string, args ...any) {
	if l == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	line := FormatLine(time.Now(), severity, message(format, args))
	if l.file != nil {
		if _, err := l.file.WriteString(line); err != nil && l.writeErr == nil {
			l.writeErr = err
		}
	}
}

// message formats a line. Its errors are in plain words, as in the window;
// the log adds what they leave out: the number of the Windows error and what
// the user does about it.
func message(format string, args []any) string {
	text := problem.Format(format, args...)
	for _, a := range args {
		err, ok := a.(error)
		if !ok {
			continue
		}
		if code := problem.SystemCode(err); code != 0 {
			text += fmt.Sprintf(" (Windows error %d)", code)
		}
		if _, remedy := problem.Split(err); remedy != "" {
			text = strings.TrimSuffix(text, ".") + ". Remedy: " + remedy
		}
	}
	return text
}
