package flow

import (
	"errors"
	"testing"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// fakeDialogs answers the questions as the test scripts them.
type fakeDialogs struct {
	memory       interact.MemoryAnswer
	questions    []any
	plans        []interact.BackupPlan
	opts         []interact.BackupStartOptions
	password     func(interact.SecretQuestion) ([]byte, error)
	newPw        func() ([]byte, []byte, bool)
	start        interact.BackupStart
	confirm      []byte // the confirmation NewPassword answered
	recovery     bool
	choiceSecret []byte
	// What the restore and verification dialogs got and answer.
	restorePlans []interact.RestorePlan
	verifyPlans  []interact.VerifyPlan
	lockWaits    []string
	starts       int
	confirmStart bool
	codes        [][]byte
	codeOK       bool
	refusal      interact.YubiKeyRefusalAnswer
}

func (f *fakeDialogs) BackupPlan(p interact.BackupPlan, answer func()) {
	f.plans = append(f.plans, p)
	answer()
}
func (f *fakeDialogs) ConfirmBackupStart(o interact.BackupStartOptions, answer func(interact.BackupStart, error)) {
	f.opts = append(f.opts, o)
	answer(f.start, nil)
}
func (f *fakeDialogs) RestorePlan(p interact.RestorePlan, answer func()) {
	f.restorePlans = append(f.restorePlans, p)
	answer()
}
func (f *fakeDialogs) VerifyPlan(p interact.VerifyPlan, answer func()) {
	f.verifyPlans = append(f.verifyPlans, p)
	answer()
}
func (f *fakeDialogs) LockWait(text string, answer func()) {
	f.lockWaits = append(f.lockWaits, text)
	answer()
}
func (f *fakeDialogs) ConfirmStart(answer func(bool, error)) {
	f.starts++
	answer(f.confirmStart, nil)
}
func (f *fakeDialogs) ChooseUnlockMethod(_ interact.UnlockChoice, answer func(bool, []byte, error)) {
	answer(f.recovery, f.choiceSecret, nil)
}
func (f *fakeDialogs) YubiKeyRefused(q interact.YubiKeyRefusal, answer func(interact.YubiKeyRefusalAnswer, error)) {
	f.questions = append(f.questions, q)
	answer(f.refusal, nil)
}
func (f *fakeDialogs) MemoryShort(q interact.MemoryQuestion, answer func(interact.MemoryAnswer, error)) {
	f.questions = append(f.questions, q)
	answer(f.memory, nil)
}
func (f *fakeDialogs) RecoveryCode(code []byte, answer func(bool)) {
	f.codes = append(f.codes, code)
	answer(f.codeOK)
}
func (f *fakeDialogs) Password(q interact.SecretQuestion, answer func([]byte, error)) {
	f.questions = append(f.questions, q)
	answer(f.password(q))
}
func (f *fakeDialogs) NewPassword(q interact.NewPasswordQuestion, answer func([]byte, []byte, bool)) {
	f.questions = append(f.questions, q)
	pw, confirm, ok := f.newPw()
	f.confirm = confirm
	answer(pw, confirm, ok)
}

// newTestUI returns a UI whose questions a goroutine shows like the UI
// thread does.
func newTestUI(t *testing.T, d Dialogs) *UI {
	t.Helper()
	notes := make(chan int, 100)
	b := NewBridge(func(kind int) { notes <- kind })
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case k := <-notes:
				if k == NoteQuestion {
					b.ShowNext()
				}
			case <-stop:
				return
			}
		}
	}()
	return NewUI(b, d)
}

// The dialogs get the workflow's question as it is (refactoring 2.0 RF-26).
func TestUIPasswordPassesTheQuestionOn(t *testing.T) {
	t.Parallel()
	d := &fakeDialogs{password: func(interact.SecretQuestion) ([]byte, error) { return []byte("pw"), nil }}
	u := newTestUI(t, d)
	wrong := errors.New("Wrong password.")
	retry := interact.SecretQuestion{Attempt: interact.Attempt{N: 2, Left: 2, Failure: wrong}}
	if _, err := u.Password(retry); err != nil {
		t.Fatal(err)
	}
	got, ok := d.questions[0].(interact.SecretQuestion)
	if !ok || !got.Retry() || got.Left != 2 || got.Failure != wrong {
		t.Fatalf("the dialog got %+v", d.questions[0])
	}
}

func TestUINewPasswordChecksTheConfirmation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pw, confirm string
		ok          bool
		want        error
	}{
		{"secret", "secret", true, nil},
		{"secret", "Secret", true, interact.ErrPasswordMismatch},
		{"", "", true, interact.ErrPasswordEmpty},
		{"secret", "secret", false, interact.ErrCancelled},
	} {
		d := &fakeDialogs{newPw: func() ([]byte, []byte, bool) { return []byte(tc.pw), []byte(tc.confirm), tc.ok }}
		u := newTestUI(t, d)
		pw, err := u.NewPassword(interact.NewPasswordQuestion{MinLength: 12})
		if !errors.Is(err, tc.want) || (err == nil && string(pw) != tc.pw) {
			t.Fatalf("%q/%q: %q, %v; want %v", tc.pw, tc.confirm, pw, err, tc.want)
		}
		if tc.ok {
			for _, b := range d.confirm {
				if b != 0 {
					t.Fatalf("%q/%q: the confirmation must be zeroed", tc.pw, tc.confirm)
				}
			}
		}
	}
}

func TestUIPlansAndStartReachTheDialogs(t *testing.T) {
	t.Parallel()
	d := &fakeDialogs{start: interact.BackupFull}
	u := newTestUI(t, d)
	u.ShowBackupPlan(interact.BackupPlan{BackupDir: "D:/Backups"})
	choice, err := u.ConfirmBackupStart(interact.BackupStartOptions{OfferFull: true})
	if err != nil || choice != interact.BackupFull || len(d.plans) != 1 || d.plans[0].BackupDir != "D:/Backups" || !d.opts[0].OfferFull {
		t.Fatalf("choice %v, err %v, plans %+v, opts %+v", choice, err, d.plans, d.opts)
	}
}

func TestUIRestoreAndVerifyReachTheDialogs(t *testing.T) {
	t.Parallel()
	d := &fakeDialogs{confirmStart: true}
	u := newTestUI(t, d)
	u.ShowRestorePlan(interact.RestorePlan{Destination: "E:/Restore"})
	u.ShowVerifyPlan(interact.VerifyPlan{Bytes: 42})
	started, err := u.ConfirmStart()
	if err != nil || !started || d.starts != 1 {
		t.Fatalf("start %v, err %v, %d questions", started, err, d.starts)
	}
	if len(d.restorePlans) != 1 || d.restorePlans[0].Destination != "E:/Restore" || len(d.verifyPlans) != 1 || d.verifyPlans[0].Bytes != 42 {
		t.Fatalf("plans: restore %+v, verify %+v", d.restorePlans, d.verifyPlans)
	}
	if u.WaitingForLock("locked, waiting"); len(d.lockWaits) != 1 || d.lockWaits[0] != "locked, waiting" {
		t.Fatalf("lock wait: %q", d.lockWaits)
	}

	d.confirmStart = false
	if started, err := u.ConfirmStart(); err != nil || started {
		t.Fatalf("declined start: %v, %v", started, err)
	}
}

func TestUIRecoveryCodeAnswers(t *testing.T) {
	t.Parallel()
	d := &fakeDialogs{codeOK: true}
	u := newTestUI(t, d)
	if err := u.ShowRecoveryCode([]byte("CODE")); err != nil || len(d.codes) != 1 || string(d.codes[0]) != "CODE" {
		t.Fatalf("shown code: %v, %q", err, d.codes)
	}

	d.codeOK = false
	if err := u.ShowRecoveryCode([]byte("CODE")); !errors.Is(err, interact.ErrCancelled) {
		t.Fatalf("closing the code without confirming cancels, got %v", err)
	}
}

func TestUIResultLogAndProgressReachTheBridge(t *testing.T) {
	t.Parallel()
	u := NewUI(NewBridge(func(int) {}), &fakeDialogs{})
	if u.b.FinalResult() != nil || u.b.LogPath() != "" {
		t.Fatal("a new operation has no result and no log")
	}
	u.LogStarted("D:/Backups/2026-09-30_ABC123.log", `C:\Temp\restoresafe-1-2026-09-30_ABC123.log`)
	u.Progress(interact.Progress{Item: "Docs", Done: 7})
	u.ShowResult(interact.Result{Warnings: 2})
	if r := u.b.FinalResult(); r == nil || r.Warnings != 2 {
		t.Fatalf("result %+v", r)
	}
	if u.b.LogPath() != "D:/Backups/2026-09-30_ABC123.log" || u.b.TakeProgress().Done != 7 {
		t.Fatal("log path or progress lost")
	}
	if path, live := u.b.LiveLog(); path != "D:/Backups/2026-09-30_ABC123.log" || live != `C:\Temp\restoresafe-1-2026-09-30_ABC123.log` {
		t.Fatalf("live log %q, %q", path, live)
	}
}

// TestUILogFailureReachesTheRun: the first problem with the log stays, the
// run's lines are read from the copy in TEMP, and the machine keeps the
// failure for the result card (RF-109).
func TestUILogFailureReachesTheRun(t *testing.T) {
	t.Parallel()
	u := NewUI(NewBridge(func(int) {}), &fakeDialogs{})
	b := u.b
	u.LogStarted("D:/Backups/2026-09-30_ABC123.log", "")
	if b.LogFailure() != nil || b.RunLog() != "D:/Backups/2026-09-30_ABC123.log" {
		t.Fatalf("before a failure: %+v, %q", b.LogFailure(), b.RunLog())
	}
	u.LogFailed(interact.LogFailure{Kind: interact.LogKept, Err: errors.New("access denied"), Kept: `C:\Temp\restoresafe-1.log`})
	u.LogFailed(interact.LogFailure{Kind: interact.LogIncomplete})
	if f := b.LogFailure(); f == nil || f.Kind != interact.LogKept {
		t.Fatalf("failure %+v, want the first one", f)
	}
	if b.RunLog() != `C:\Temp\restoresafe-1.log` {
		t.Fatalf("run log %q, want the copy in TEMP", b.RunLog())
	}

	var m Machine
	m.Start(OpBackup)
	m.Done(End{Err: errors.New("disk full"), LogPath: b.LogPath(), LogFailure: b.LogFailure()}, time.Now())
	if r := m.Current(); r.LogFailure == nil || r.LogFailure.Kept != `C:\Temp\restoresafe-1.log` {
		t.Fatalf("run %+v", r)
	}
}

func TestMachineRecordsThePlansShown(t *testing.T) {
	t.Parallel()
	var m Machine
	m.PlanShown(interact.BackupPlan{}) // idle: nothing to record
	m.Start(OpVerify)
	m.PlanShown(interact.BackupPlan{BackupDir: "D:/Backups"})
	m.VerifyPlanShown(interact.VerifyPlan{Bytes: 1})
	m.RestorePlanShown(interact.RestorePlan{Destination: "E:/"})
	r := m.Current()
	if r.Plan == nil || r.Plan.BackupDir != "D:/Backups" || r.Verify == nil || r.Verify.Bytes != 1 || r.Restore == nil || r.Restore.Destination != "E:/" {
		t.Fatalf("plans not recorded: %+v", r)
	}
}

func TestMachineClosesAfterTheUserConfirmedCancelAndClose(t *testing.T) {
	t.Parallel()
	var m Machine
	m.CloseConfirmed() // idle: nothing to record
	m.Start(OpBackup)
	m.Confirmed(time.Now())
	if m.CloseRequested() != CloseAsk {
		t.Fatal("closing while running asks")
	}
	m.CloseConfirmed()
	m.Cancelling()
	if !m.Done(End{Err: errors.New("Backup cancelled.")}, time.Now()) {
		t.Fatal("the window closes once the cancelled worker has finished")
	}
}

func TestUICancelAnswersQuestions(t *testing.T) {
	t.Parallel()
	u := NewUI(NewBridge(func(int) {}), &fakeDialogs{})
	u.b.Close()
	if choice, err := u.ConfirmBackupStart(interact.BackupStartOptions{}); choice != interact.BackupCancel || err != nil {
		t.Fatalf("start after cancel: %v, %v", choice, err)
	}
	if _, err := u.Password(interact.SecretQuestion{}); !errors.Is(err, interact.ErrCancelled) {
		t.Fatalf("password after cancel: %v", err)
	}
}

func TestMachineLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	var m Machine
	if m.Busy() || m.CancelRequested() != CancelIgnore || m.CloseRequested() != CloseNow {
		t.Fatal("idle: nothing runs, closing closes")
	}
	if !m.Start(OpBackup) || m.Start(OpVerify) {
		t.Fatal("one operation at a time")
	}
	if m.CancelRequested() != CancelNow {
		t.Fatal("while planning, Cancel needs no confirmation: nothing is written")
	}
	m.Confirmed(now)
	if m.Stage() != StageRunning || !m.Current().Started.Equal(now) || m.CancelRequested() != CancelAsk || m.CloseRequested() != CloseAsk {
		t.Fatalf("running: %+v", m.Current())
	}
	m.Cancelling()
	if m.CancelRequested() != CancelIgnore || !m.Busy() {
		t.Fatal("cancelling: a second Cancel does nothing")
	}
	if m.CloseRequested() != CloseAfterCancel {
		t.Fatal("closing while cancelling waits for the worker")
	}
	if !m.Done(End{Err: errors.New("Backup cancelled.")}, now) || m.Stage() != StageFinished || !m.Current().Cancelled {
		t.Fatal("the window closes once the worker has finished")
	}
	if !m.Start(OpBackup) {
		t.Fatal("a finished run does not block the next")
	}
}

func TestMachineClosingWhilePlanningCancels(t *testing.T) {
	t.Parallel()
	var m Machine
	m.Start(OpRestore)
	if m.CloseRequested() != CloseAfterCancel {
		t.Fatal("closing while planning cancels and closes")
	}
	if !m.Done(End{}, time.Now()) {
		t.Fatal("the window closes when the worker is done")
	}
	m.Dismiss()
	if m.Current() != nil {
		t.Fatal("dismiss ends the run")
	}
}

func TestMachineProgressResetsTheSpeedPerStep(t *testing.T) {
	t.Parallel()
	var m Machine
	now := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	m.Start(OpBackup)
	m.Progressed(interact.Progress{Done: 5}, now) // ignored while planning
	if m.Current().Progress.Done != 0 {
		t.Fatal("progress before the start is ignored")
	}
	m.Confirmed(now)
	step := interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Docs", Total: 100}
	for i := range 4 {
		step.Done = int64(i * 10)
		m.Progressed(step, now.Add(time.Duration(i)*time.Second))
	}
	if r := m.Current().Speed.Rate(); r != 10 {
		t.Fatalf("rate %v, want 10 bytes/s", r)
	}
	step.Index, step.Item, step.Done = 2, "Pics", 1
	m.Progressed(step, now.Add(4*time.Second))
	if r := m.Current().Speed.Rate(); r != 0 {
		t.Fatalf("a new folder starts a new rate, got %v", r)
	}
}

func TestSpeedRate(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	var s Speed
	for i := range 21 {
		s.Add(start.Add(time.Duration(i)*time.Second), int64(i)*1_000_000)
	}
	if r := s.Rate(); r != 1_000_000 {
		t.Fatalf("rate %v", r)
	}
	var back Speed
	back.Add(start, 100)
	back.Add(start.Add(time.Second), 50)
	if back.Rate() != 0 {
		t.Fatal("going back starts over")
	}
}

func TestMachineRecordsTheFoldersBackedUp(t *testing.T) {
	t.Parallel()
	var m Machine
	now := time.Date(2026, 9, 30, 9, 0, 0, 0, time.UTC)
	m.Start(OpBackup)
	m.Confirmed(now)
	m.Progressed(interact.Progress{Phase: interact.PhaseUnlocking}, now)
	docs := naming.BackupEntry{DirectoryName: "Docs", ChainID: "ABC123", Date: "2026-09-30"}
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 2, Item: "Docs", Set: docs, Done: 90, Total: 100}, now)
	m.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 2, Count: 2, Item: "Pics", Done: 7}, now)
	if f := m.Current().Finished; len(f) != 1 || f[0] != (FolderDone{Name: "Docs", Bytes: 100, Set: docs}) {
		t.Fatalf("after the first folder: %+v", f)
	}
	m.Done(End{Result: &interact.Result{}}, now)
	if f := m.Current().Finished; len(f) != 2 || f[1] != (FolderDone{Name: "Pics", Bytes: 7}) {
		t.Fatalf("a successful run finishes its last folder: %+v", f)
	}

	var failed Machine
	failed.Start(OpBackup)
	failed.Confirmed(now)
	failed.Progressed(interact.Progress{Phase: interact.PhaseBackingUp, Index: 1, Count: 1, Item: "Docs", Done: 5}, now)
	failed.Done(End{Err: errors.New("disk full")}, now)
	if f := failed.Current().Finished; len(f) != 0 {
		t.Fatalf("a failed folder is not finished: %+v", f)
	}
}

func TestUIPasswordTypedWithTheUnlockChoice(t *testing.T) {
	t.Parallel()
	asked := 0
	d := &fakeDialogs{choiceSecret: []byte("typed"), password: func(interact.SecretQuestion) ([]byte, error) { asked++; return []byte("again"), nil }}
	u := newTestUI(t, d)
	if recovery, err := u.ChooseUnlockMethod(interact.UnlockChoice{}); recovery || err != nil {
		t.Fatalf("choice %v %v", recovery, err)
	}
	if pw, err := u.Password(interact.SecretQuestion{Attempt: interact.Attempt{N: 1}}); string(pw) != "typed" || err != nil || asked != 0 {
		t.Fatalf("the password typed with the choice: %q %v (asked %d)", pw, err, asked)
	}
	// A wrong password asks again, as a retry.
	if pw, _ := u.Password(interact.SecretQuestion{Attempt: interact.Attempt{N: 2}}); string(pw) != "again" || !d.questions[0].(interact.SecretQuestion).Retry() {
		t.Fatalf("retry %q %+v", pw, d.questions)
	}

	r := &fakeDialogs{recovery: true, password: func(interact.SecretQuestion) ([]byte, error) { return []byte("CODE"), nil }}
	ur := newTestUI(t, r)
	if recovery, _ := ur.ChooseUnlockMethod(interact.UnlockChoice{}); !recovery {
		t.Fatal("the recovery code was chosen")
	}
	if code, _ := ur.Password(interact.SecretQuestion{Kind: interact.SecretRecoveryCode}); string(code) != "CODE" || len(r.questions) != 1 {
		t.Fatalf("the recovery code is asked: %q", code)
	}
}

func TestUIMemoryShortAnswers(t *testing.T) {
	t.Parallel()
	d := &fakeDialogs{memory: interact.MemoryContinue}
	u := newTestUI(t, d)
	q := interact.MemoryQuestion{Need: 4 << 30, Total: 5 << 30, CanContinue: true}
	if a, err := u.MemoryShort(q); err != nil || a != interact.MemoryContinue || len(d.questions) != 1 || d.questions[0] != q {
		t.Fatalf("answer %v, %v, asked %+v", a, err, d.questions)
	}
}

func TestUIYubiKeyRefusedAnswers(t *testing.T) {
	t.Parallel()
	d := &fakeDialogs{refusal: interact.RefusalNewKeys}
	u := newTestUI(t, d)
	q := interact.YubiKeyRefusal{RecoveryCode: true}
	if a, err := u.YubiKeyRefused(q); err != nil || a != interact.RefusalNewKeys || len(d.questions) != 1 || d.questions[0] != q {
		t.Fatalf("answer %v, %v; questions %+v", a, err, d.questions)
	}
}

// Choosing new keys after the YubiKey didn't unlock the keys shows the plan
// again: the run is back to planning, and Cancel needs no confirmation.
func TestMachineReplan(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 18, 9, 0, 0, 0, time.UTC)
	var m Machine
	m.Start(OpBackup)
	m.Confirmed(now)
	m.Progressed(interact.Progress{Phase: interact.PhaseUnlocking}, now)
	m.Replan()
	r := m.Current()
	if m.Stage() != StagePlanning || !r.Started.IsZero() || r.Progress.Phase != 0 || m.CancelRequested() != CancelNow {
		t.Fatalf("after Replan: %+v", r)
	}
	m.Confirmed(now)
	if m.Stage() != StageRunning {
		t.Fatal("the new plan can be started")
	}
	m.Cancelling()
	m.Replan()
	if m.Stage() != StageCancelling {
		t.Fatal("Replan changes only a running backup")
	}
}
