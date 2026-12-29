package backup

import (
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/plan"
)

// planMode is the kind of plan the user looks at.
type planMode int

const (
	// planAutomatic chooses full or differential per directory (core spec 6.1).
	planAutomatic planMode = iota
	// planFull makes every directory a full backup with the current keys.
	planFull
	// planNewKeys creates new keys and makes every directory a full backup.
	planNewKeys
)

// choosePlan shows the plan and asks whether to start. Choosing full backups
// or new keys shows the changed plan and asks again, until the user starts
// or cancels; start is false when the user cancelled. The sources are
// measured once, for the automatic plan. A blocked automatic plan returns
// the error of its first failed check. A newKeysReason other than "" shows
// the plan with new keys first, giving that reason. sizes are the measured
// sizes of the folders in the plan the user started, by backup name.
func choosePlan(u interact.UI, cfg *config.Config, backupDir string, sources []plan.Source, infos []catalog.SetInfo, newKeysReason string) (keys plan.Keys, folders map[string]*plan.Folder, sizes map[string]folderSize, start bool, err error) {
	now := time.Now()
	current := plan.KeysFor(cfg, infos, now)
	automatic := plan.Folders(cfg, infos, sources, current, false, now)
	measured := measureSources(cfg, backupDir, sources, automatic)
	partErr := validateBackupPartCount(cfg, sources, measured)

	mode := planAutomatic
	if newKeysReason != "" {
		mode = planNewKeys
	} else {
		newKeysReason = "New keys requested"
	}
	for {
		keys, folders = current, automatic
		switch mode {
		case planFull:
			folders = plan.Folders(cfg, infos, sources, keys, true, now)
		case planNewKeys:
			keys = plan.Keys{NewKeysReason: newKeysReason}
			folders = plan.Folders(cfg, infos, sources, keys, true, now)
		}

		p := proposal{cfg: cfg, backupDir: backupDir, sources: sources, keys: keys, folders: folders, est: measured.estimate(folders), free: fsx.ReadFreeSpace(backupDir)}
		sizes = p.est.folders
		details := p.report(yubikey.CheckConnected)
		issues, blockErr := backupPreflightIssues(p.free, sources, p.est, partErr, severalYubiKeys(cfg, keys))
		if keys.Existing == nil {
			keyIssues, keyErr := newKeyIssues(cfg)
			issues = append(issues, keyIssues...)
			if blockErr == nil {
				blockErr = keyErr
			}
		}
		for _, info := range plan.FutureDated(infos, now) {
			issues = append(issues, interact.IssueOf(interact.StatusWarn, interact.CodeSetFutureDate, plan.FutureDatedError(info)))
		}
		details.Issues = issues
		removes := plan.RetentionPreview(cfg, infos, sources, folders, now)
		u.ShowBackupPlan(p.plan(removes, details))
		if blockErr != nil && mode == planAutomatic {
			return keys, folders, sizes, false, blockErr
		}

		choice, err := u.ConfirmBackupStart(interact.BackupStartOptions{
			Blocked:        blockErr != nil,
			OfferFull:      mode == planAutomatic && plan.AnyDifferential(folders),
			OfferNewKeys:   mode != planNewKeys && current.Existing != nil,
			OfferAutomatic: mode != planAutomatic,
		})
		if err != nil {
			return keys, folders, sizes, false, err
		}
		switch choice {
		case interact.BackupAsPlanned:
			if blockErr != nil {
				return keys, folders, sizes, false, blockErr
			}
			return keys, folders, sizes, true, nil
		case interact.BackupFull:
			mode = planFull
		case interact.BackupNewKeys:
			mode = planNewKeys
		case interact.BackupAutomatic:
			mode = planAutomatic
		default:
			return keys, folders, sizes, false, nil
		}
	}
}
