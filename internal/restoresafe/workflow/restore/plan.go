package restore

import (
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/fsx"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/security/yubikey"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/job"
)

// restorePlan describes the restore for the user, from the values the
// details report was built from.
func restorePlan(items []restorePreflightItem, restorePath string, free fsx.FreeSpace, ks *container.KeySet, details interact.Report) interact.RestorePlan {
	p := interact.RestorePlan{
		Destination: restorePath,
		NeededBytes: estimateRestoreBytes(items),
		FreeBytes:   free.Known(),
		Unlock:      job.UnlockPlan(ks),
		Issues:      details.Issues,
		Details:     details,
	}
	for _, item := range items {
		sp := interact.RestoreSetPlan{SetPlan: item.SetPlan(), OutputDir: item.OutputDir, ExistingDir: item.ExistingDir}
		if item.OutputDirErr != nil {
			sp.OutputProblem, sp.OutputRemedy = problem.Split(item.OutputDirErr)
			sp.OutputCode = item.OutputDirCode
		}
		p.Sets = append(p.Sets, sp)
	}
	return p
}

// PlanDestination is the plan of restoring sets into destination, without
// asking anything: the same checks Run makes before it asks to start (the
// folders to create, the space, whether a YubiKey is connected). infos is
// the inventory of backupDir. The Restore backup window checks the choices with it
// while the user makes them.
func PlanDestination(cfg *config.Config, backupDir string, infos []catalog.SetInfo, sets []naming.BackupEntry, destination string) (interact.RestorePlan, error) {
	if strings.TrimSpace(destination) == "" {
		return interact.RestorePlan{}, problem.New("No restore destination chosen.").WithRemedy("Choose the folder to restore into.")
	}
	selected, err := job.SelectSets(infos, sets)
	if err != nil {
		return interact.RestorePlan{}, err
	}
	items := buildRestorePreflight(selected, infos, destination)
	first := selected[0].Header
	free := readTargetSpace(destination)
	details := restorePreflightReport(cfg, backupDir, destination, free, items, first.KeySet.AuthMode, yubikey.CheckConnected)
	return restorePlan(items, destination, free, &first.KeySet, details), nil
}
