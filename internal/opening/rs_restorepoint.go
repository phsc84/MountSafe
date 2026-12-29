package opening

import (
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// checkBaseLink confirms that base is exactly the full backup the
// differential was written against.
func checkBaseLink(diff, base *container.Header, baseManifestSHA256 string) error {
	switch {
	case base.IsDiff():
		return problem.Errorf("The full backup that %s of %s needs isn't a full backup.", diff.DirectoryName, diff.Date).WithRemedy("Use unmodified backup files.")
	case base.ChainID != diff.ChainID || base.DirectoryName != diff.DirectoryName || base.Date != diff.BaseDate:
		return problem.Errorf("The full backup %s_%s_%s doesn't belong to differential %d, which needs the one of %s.", base.DirectoryName, base.ChainID, base.Date, diff.DiffNumber, diff.BaseDate).WithRemedy("Use the FULL files that belong to this chain.")
	case base.KeySet.ID != diff.KeySet.ID:
		return problem.Errorf("The full backup of chain %s has other keys than differential %d.", diff.ChainID, diff.DiffNumber).WithRemedy("Use unmodified backup files.")
	case baseManifestSHA256 != diff.BaseManifestSHA256:
		return problem.Errorf("The full backup of chain %s isn't the one differential %d was made from (the checksum of its file list differs).", diff.ChainID, diff.DiffNumber).WithRemedy("Use the original FULL files of this chain.")
	}
	return nil
}
