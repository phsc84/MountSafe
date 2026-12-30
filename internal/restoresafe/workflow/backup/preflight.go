package backup

import (
	"fmt"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/cryptox"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/unlock"
)

// proposal is one plan of the backup as the user sees it: the sources, the
// keys and folder plans chosen for them, and the space they need. The
// details report and the plan are both built from it, so they describe the
// same backup.
type proposal struct {
	cfg       *config.Config
	backupDir string
	sources   []plan.Source
	keys      plan.Keys
	folders   map[string]*plan.Folder
	est       spaceEstimate
	free      fsx.FreeSpace // of the backup directory
}

// report describes what the backup will do: each source directory with its
// backup type, the backup directory, the keys, and the settings. The issues
// that block the backup are added by backupPreflightIssues.
func (p proposal) report(checkYubiKeyConnected func() error) interact.Report {
	var maxPartCount int64
	splitSizeBytes := p.cfg.SplitSizeMB * 1024 * 1024
	for _, size := range p.est.folders {
		maxPartCount = max(maxPartCount, estimatePartCount(size.full, size.files, splitSizeBytes))
	}

	directories := []interact.Row{interact.Heading("Source directory(s)")}
	for _, src := range p.sources {
		var details []string
		if src.BackupName != naming.DirectoryBaseName(src.Resolved) {
			details = append(details, "backup name: "+src.BackupName)
		}

		if src.Err != nil {
			directories = append(directories, interact.Item(interact.StatusError, src.Resolved, append(details, src.Err.Error())...))
			continue
		}
		status := interact.StatusOK
		if src.Warning != "" {
			status = interact.StatusWarn
			details = append(details, src.Warning)
		}
		if folder := p.folders[src.BackupName]; folder != nil && !src.Skip {
			reasonLabel := "reason: "
			if folder.IsDiff() {
				reasonLabel = ""
			}
			details = append(details, fmt.Sprintf("%s backup (%s%s)", folder.Label(), reasonLabel, folder.Reason))
		}
		directories = append(directories, interact.Item(status, src.Resolved, details...))
	}
	for _, warning := range p.est.warnings {
		directories = append(directories, interact.Item(interact.StatusWarn, "size estimate: "+warning))
	}
	directories = append(directories, interact.Heading("Backup directory"), interact.Item(interact.StatusOK, p.backupDir))
	directories = append(directories, job.AuthRows(p.cfg.AuthenticationMode.Label(), p.cfg.UseYubiKey(), "backup", checkYubiKeyConnected)...)
	directories = append(directories, keyPlanRows(p.keys)...)

	settings := []interact.Row{interact.Field("Needed space", p.est.neededText())}
	if p.est.anyDiff {
		settings = append(settings, interact.Item(interact.StatusInfo, "The estimate leaves out files in folders moved or renamed since the full backup; a differential backs them up again."))
	}
	if p.free.Err != nil {
		settings = append(settings, interact.Field("Free space", problem.Format("unknown (%v)", p.free.Err)))
	} else {
		settings = append(settings, interact.Field("Free space", fsx.FormatBytesBinary(p.free.Bytes)))
	}
	settings = append(settings, interact.Field("Split size", fmt.Sprintf("%d MB", p.cfg.SplitSizeMB)))
	if advisory := partCountAdvisory(maxPartCount); advisory != "" {
		settings = append(settings, interact.Item(interact.StatusWarn, advisory))
	}
	settings = append(settings, interact.Field("Retention", retentionSummary(p.cfg.RetentionKeep, p.cfg.Differential.RetentionKeepDifferentials)))
	verifyAfter := "disabled"
	if p.cfg.VerifyAfterBackup {
		verifyAfter = "enabled"
	}
	settings = append(settings, interact.Field("Verify after backup", verifyAfter))
	excludeInfo := "none"
	if n := len(p.cfg.Exclude); n > 0 {
		excludeInfo = strings.Join(p.cfg.Exclude, ", ")
	}
	settings = append(settings, interact.Field("Exclude", excludeInfo))
	unreadable := "abort backup (fail)"
	if p.cfg.SkipUnreadableFiles() {
		unreadable = "skip and warn (skip)"
	}
	settings = append(settings,
		interact.Field("Unreadable files", unreadable),
	)
	settings = append(settings, argon2Rows(p.cfg, p.keys)...)
	settings = append(settings, interact.Field("Log level", strings.ToLower(p.cfg.LogLevel)))

	return interact.Report{Title: "Backup preflight", Sections: []interact.Section{{Rows: directories}, {Rows: settings}}}
}

// keyPlanRows state whether the run reuses the existing keys or creates new
// ones, and what that means for the user.
func keyPlanRows(keys plan.Keys) []interact.Row {
	if keys.Existing != nil {
		return []interact.Row{interact.Field("Keys", "existing keys, "+keys.Existing.Summary())}
	}
	return []interact.Row{
		interact.Field("Keys", "new keys will be created"),
		interact.Item(interact.StatusInfo, keys.NewKeysReason+": new keys will be created and every source directory gets a full backup."),
		interact.Item(interact.StatusInfo, "Passwords, YubiKey registrations, and recovery codes of earlier keys do not open the new backups (they still open older backups)."),
	}
}

// argon2Rows state the Argon2id settings that protect this backup: those
// stored in reused keys, or the configured ones of new keys.
func argon2Rows(cfg *config.Config, keys plan.Keys) []interact.Row {
	set := cfg.Argon2
	if keys.Existing != nil {
		set = keys.Existing.Settings()
	}
	rows := []interact.Row{interact.Field("KDF (Argon2id)", fmt.Sprintf("time=%d  memory=%d MB  threads=%d", set.Time, set.MemoryMB, set.Threads))}
	if keptSettings(cfg, keys) != nil {
		rows = append(rows, interact.Item(interact.StatusInfo, "These are the settings stored in your keys; argon2 in config.yaml has others, which count only for new keys."))
	}
	return rows
}

// keptSettings returns the settings stored in reused keys when the
// configuration has others; nil otherwise.
func keptSettings(cfg *config.Config, keys plan.Keys) *config.Argon2 {
	if keys.Existing == nil {
		return nil
	}
	if set := keys.Existing.Settings(); set != cfg.Argon2 {
		return &set
	}
	return nil
}

// backupPreflightIssues runs the checks that block a backup and returns them
// as report issues, together with the error of the first failed check.
// partErr is the result of validateBackupPartCount, which does not depend on
// the plan. A differential whose estimate fits, but that would not fit if it
// stored every file again, gets a warning instead of an error.
func backupPreflightIssues(free fsx.FreeSpace, sources []plan.Source, est spaceEstimate, partErr, yubiKeysErr error) ([]interact.Issue, error) {
	var issues []interact.Issue
	var first error
	targetWarn, targetErr := validateTargetSpaceForBackup(free, est)
	for _, check := range []struct {
		err  error
		code interact.Code
	}{
		{validateSourceDirectories(sources), sourceProblemCode(sources)},
		{targetErr, interact.CodeSpaceInsufficient},
		{partErr, interact.CodePartLimit},
		{yubiKeysErr, interact.CodeYubiKeysConnected},
	} {
		if check.err == nil {
			continue
		}
		if first == nil {
			first = check.err
		}
		issue := interact.IssueOf(interact.StatusError, check.code, check.err)
		issues = append(issues, issue)
	}
	if targetWarn != "" {
		issues = append(issues, interact.Issue{Status: interact.StatusWarn, Code: interact.CodeSpaceEstimateOnly, Text: targetWarn})
	}
	return issues, first
}

// newKeyIssues checks the argon2 settings for a backup that creates keys
// (KDF spec 5.1): the issues, and the first that blocks it as an error. A
// setting outside the read limits blocks, one outside the enrollment limits
// is a warning, and so is more memory than the default, which every PC that
// restores needs.
func newKeyIssues(cfg *config.Config) ([]interact.Issue, error) {
	const remedy = "Change it in config.yaml, or remove the argon2 settings to use the defaults."
	var issues []interact.Issue
	var first error
	add := func(status interact.Status, code interact.Code, err error) {
		issues = append(issues, interact.IssueOf(status, code, err))
		if status == interact.StatusError && first == nil {
			first = err
		}
	}
	for _, f := range cfg.Argon2.Findings() {
		status, code := interact.StatusWarn, interact.CodeArgon2NotAdvised
		if f.OutOfRange {
			status, code = interact.StatusError, interact.CodeArgon2OutOfRange
		}
		add(status, code, problem.New(f.Text()).WithRemedy(remedy))
	}
	if first != nil {
		return issues, first
	}
	if err := enrollErrorFn(cfg.Argon2.MemoryMB); err != nil {
		add(interact.StatusError, interact.CodeMemoryInsufficient, err)
	} else if need := uint64(cfg.Argon2.MemoryMB) << 20; need > uint64(cryptox.DefaultArgon2Params.MemoryKB)<<10 {
		add(interact.StatusWarn, interact.CodeNewKeysMemory, problem.Errorf("New keys need %s of memory on every PC that restores these backups.", fsx.FormatMemory(need)))
	}
	return issues, first
}

// enrollErrorFn is replaced in tests.
var enrollErrorFn = unlock.EnrollError

// sourceProblemCode is CodeSourceMissing when a source directory does not
// exist, CodeSourceInvalid for any other problem with the sources.
func sourceProblemCode(sources []plan.Source) interact.Code {
	for _, src := range sources {
		if src.Err != nil && job.SourceProblemCode(src.Err) == interact.CodeSourceMissing {
			return interact.CodeSourceMissing
		}
	}
	return interact.CodeSourceInvalid
}

func validateSourceDirectories(sources []plan.Source) error {
	return job.ValidatePreflightItems(
		sources,
		func(src plan.Source) bool { return src.Err != nil },
		"One folder can't be backed up.", "%d folders can't be backed up.",
		"Solve the problems listed, then start the backup again.",
	)
}

func runnableSourceCount(sources []plan.Source) int {
	count := 0
	for _, source := range sources {
		if source.Err != nil || source.Skip {
			continue
		}
		count++
	}
	return count
}

// plan describes the plan for the user: what happens to each source
// directory, the space, the keys, and what retention removes afterwards. It
// uses the values the details report was built from.
func (p proposal) plan(removes []catalog.SetInfo, details interact.Report) interact.BackupPlan {
	bp := interact.BackupPlan{
		BackupDir:   p.backupDir,
		NeededBytes: p.est.likely,
		AllBytes:    p.est.full,
		FreeBytes:   p.free.Known(),
		Keys:        keyPlanFor(p.cfg, p.keys),
		VerifyAfter: p.cfg.VerifyAfterBackup,
		Removes:     removes,
		Issues:      details.Issues,
		Details:     details,
	}
	for _, src := range p.sources {
		fp := interact.FolderPlan{Name: src.BackupName, Path: src.Resolved, Skipped: src.Skip, Warning: src.Warning, Note: src.Note}
		if src.Err != nil {
			fp.Problem, fp.Remedy = problem.Split(src.Err)
		} else if folder := p.folders[src.BackupName]; folder != nil && !src.Skip {
			fp.Reason = folder.Reason
			if folder.IsDiff() {
				fp.Differential = true
				fp.DiffNumber = folder.DiffNumber
				fp.BaseCreated = folder.Base.Created()
			}
			size := p.est.folders[src.BackupName]
			fp.EstimatedBytes, fp.AllBytes = size.likely, size.full
			fp.LeftOut, fp.Other, fp.BadNames, fp.Online, fp.OnlineBytes = size.leftOut, size.other, size.badNames, size.online, size.onlineBytes
		}
		bp.Folders = append(bp.Folders, fp)
	}
	return bp
}

// keyPlanFor says which keys lock the new backups and which prompts unlock
// or create them.
func keyPlanFor(cfg *config.Config, keys plan.Keys) interact.KeyPlan {
	if ks := keys.Existing; ks != nil {
		mode := ks.AuthMode
		kp := interact.KeyPlan{Password: mode != config.AuthModeYubiKey, YubiKey: mode.UsesYubiKey(), Kept: keptSettings(cfg, keys)}
		// New keys would be stronger only with settings that are.
		if len(cfg.Argon2.Findings()) == 0 {
			kp.WeakMemory = uint64(ks.WeakMemory()) << 10
		}
		return kp
	}
	return interact.KeyPlan{New: true, NewKeysReason: keys.NewKeysReason, Password: !cfg.IsYubiKeyOnly(), YubiKey: cfg.UseYubiKey(), RecoveryCode: cfg.CreatesRecoveryCode()}
}

// severalYubiKeys returns an error when the keys the backup uses need a
// YubiKey and more than one is connected: new keys would register the one
// the user touches, and nothing would say which (GUI spec decision 12).
func severalYubiKeys(cfg *config.Config, keys plan.Keys) error {
	mode := cfg.AuthenticationMode
	if keys.Existing != nil {
		mode = keys.Existing.AuthMode
	}
	if !mode.UsesYubiKey() {
		return nil
	}
	if n, err := countYubiKeysFn(); err == nil && n > 1 {
		return yubikey.SeveralError(n)
	}
	return nil
}
