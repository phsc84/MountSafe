package logging_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/phsc84/mountsafe/internal/restoresafe/buildinfo"
	"github.com/phsc84/mountsafe/internal/restoresafe/logging"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

func TestLoggerWritesEveryLevel(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "2026-06-05_LEVEL1.log")
	log, err := logging.NewLogger(logPath, "debug")
	if err != nil {
		t.Fatal(err)
	}
	if !log.HasFile() {
		t.Fatal("a logger of NewLogger has a log file")
	}
	log.Info("output info %d", 1)
	log.Debug("output debug %d", 2)
	log.Warn("output warn %d", 3)
	log.Error("output error %d", 4)
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	output := string(data)

	if !strings.Contains(output, "output info 1") {
		t.Fatalf("expected info output, got %q", output)
	}
	if !strings.Contains(output, "output debug 2") {
		t.Fatalf("expected debug output, got %q", output)
	}
	if !strings.Contains(output, "] ERROR - output error 4") {
		t.Fatalf("expected an ERROR line, got %q", output)
	}
	if !strings.Contains(output, "WARN  - output warn 3") {
		t.Fatalf("expected warn output, got %q", output)
	}
}

func TestNilLoggerMethodsAreSafe(t *testing.T) {
	var log *logging.Logger
	log.Close()
	log.Info("ignored")
	log.Debug("ignored")
	log.Warn("ignored")
	log.Warn("ignored")

	if log.HasFile() {
		t.Fatal("a nil logger has no log file")
	}
}

func TestNewLoggerRecordsVersionOnFreshLogOnce(t *testing.T) {
	prev := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = prev })
	buildinfo.Version = "9.9.9"

	logPath := filepath.Join(t.TempDir(), "2026-06-05_ABC123.log")

	// Fresh log: the version banner is written as the first line.
	log, err := logging.NewLogger(logPath, "info")
	if err != nil {
		t.Fatalf("NewLogger returned error: %v", err)
	}
	log.Info("backup work")
	log.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "RestoreSafe v9.9.9") {
		t.Fatalf("expected version banner in fresh log, got %q", content)
	}
	firstLine := strings.SplitN(content, "\n", 2)[0]
	if !strings.Contains(firstLine, "RestoreSafe v9.9.9") {
		t.Fatalf("expected version banner on the first line, got first line %q", firstLine)
	}

	// Reopening the same log (as restore/verify do) appends without a second banner.
	log2, err := logging.NewLogger(logPath, "info")
	if err != nil {
		t.Fatalf("NewLogger (reopen) returned error: %v", err)
	}
	log2.Info("restore work")
	log2.Close()

	data, err = os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file after reopen: %v", err)
	}
	if got := strings.Count(string(data), "RestoreSafe v9.9.9"); got != 1 {
		t.Fatalf("expected exactly one version banner after reopen, got %d in %q", got, string(data))
	}
}

// A restore and a verification of one backup run may log to the same file at
// the same time; neither may lose the other's lines.
func TestLoggersOfTheSameFileAtOnceKeepEachOthersLines(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "2026-06-05_TWO001.log")
	if err := os.WriteFile(logPath, []byte("[2026-06-05 10:00:00] INFO  - backup work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	restore, err := logging.NewLogger(logPath, "info")
	if err != nil {
		t.Fatal(err)
	}
	restore.Info("restore work")
	verify, err := logging.NewLogger(logPath, "info") // starts while the restore runs
	if err != nil {
		t.Fatal(err)
	}
	verify.Info("verify work")
	verify.Close()
	restore.Close()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"backup work", "restore work", "verify work"} {
		if strings.Count(string(data), want) != 1 {
			t.Fatalf("expected %q once in the log, got %q", want, data)
		}
	}
}

func TestCloseKeepsTheTempFileWhenTheLogCannotBeWritten(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "gone", "2026-06-05_GONE01.log")
	log, err := logging.NewLogger(logPath, "info")
	if err != nil {
		t.Fatal(err)
	}
	log.Info("the only copy")
	err = log.Close()

	var fe *logging.FileError
	if !errors.As(err, &fe) || fe.Kept == "" || !strings.Contains(fe.Error(), "can't be written to") {
		t.Fatalf("expected the failure with the temp file, got %v", err)
	}
	t.Cleanup(func() { os.Remove(fe.Kept) })
	if data, err := os.ReadFile(fe.Kept); err != nil || !strings.Contains(string(data), "the only copy") {
		t.Fatalf("expected the temp file to keep the lines, got %q (%v)", data, err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("a second Close reported %v", err)
	}
}

// Until Close, the run's lines are in the file LivePath names, so a
// frontend can show them while the run lasts; the log file gets them at
// Close, and the live file is gone then.
func TestLivePathHoldsTheLinesUntilClose(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "2026-12-10_X1PCDB.log")
	l, err := logging.NewLogger(path, "info")
	if err != nil {
		t.Fatal(err)
	}
	l.Info("Backup started")
	live := l.LivePath()
	data, err := os.ReadFile(live)
	if err != nil || !strings.Contains(string(data), "Backup started") {
		t.Fatalf("live file %q: %q, %v", live, data, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the log file must not exist before Close: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(live); !os.IsNotExist(err) {
		t.Fatalf("the live file must be gone after Close: %v", err)
	}
	if (*logging.Logger)(nil).LivePath() != "" {
		t.Fatal("a logger without a file has no live file")
	}
}

// A line words its errors as the window does and adds what that leaves out:
// the number of the Windows error, and the remedy (RF-132).
func TestLogLineOfAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.log")
	log, err := logging.NewLogger(path, "info")
	if err != nil {
		t.Fatal(err)
	}
	busy := &os.PathError{Op: "open", Path: `C:\Docs\a.txt`, Err: windows.ERROR_SHARING_VIOLATION}
	log.Error("%v", problem.Errorf("docs wasn't backed up: %w.", busy).WithRemedy("Close it."))
	log.Warn("Old logs can't be deleted: %v", busy)
	log.Info("Nothing: %v", errors.New("no system error"))
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{
		`ERROR - docs wasn't backed up: C:\Docs\a.txt: another program is using it (Windows error 32). Remedy: Close it.`,
		`WARN  - Old logs can't be deleted: C:\Docs\a.txt: another program is using it (Windows error 32)`,
		"INFO  - Nothing: no system error",
	} {
		if !strings.Contains(string(data), want+"\n") {
			t.Errorf("no line %q in %q", want, data)
		}
	}
	var fe *logging.FileError
	if err := fmt.Errorf("run: %w", &logging.FileError{Err: busy}); !errors.As(err, &fe) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Error("the cause of a FileError must stay reachable")
	}
}
