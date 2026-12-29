package plan

import (
	"strings"
	"time"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/catalog"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/naming"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// Keys says whether a backup run reuses the current key set or creates new
// keys (enrollment).
type Keys struct {
	// Existing is the key set to reuse; nil means new keys are created.
	Existing *container.KeySet
	// Source is the set Existing was read from, which proves it before it is
	// reused (core spec 6.3).
	Source naming.BackupEntry
	// NewKeysReason explains why new keys are created.
	NewKeysReason string
}

// KeysFor selects the key set of the newest complete backup that isn't dated
// in the future (core spec 6.1.1) when it matches the configuration;
// otherwise new keys are needed.
func KeysFor(cfg *config.Config, infos []catalog.SetInfo, now time.Time) Keys {
	src := catalog.KeySource(infos, now)
	if src == nil {
		return Keys{NewKeysReason: "No existing keys found in the backup directory"}
	}
	ks := src.Header.KeySet
	if reason := catalog.KeySetMismatch(cfg, &ks); reason != "" {
		return Keys{NewKeysReason: strings.ToUpper(reason[:1]) + reason[1:]}
	}
	return Keys{Existing: &ks, Source: src.Entry}
}

// FutureDated returns the complete sets dated in the future (core spec
// 6.1.1): neither the source of the keys nor a base, and kept by retention.
func FutureDated(infos []catalog.SetInfo, now time.Time) []catalog.SetInfo {
	var out []catalog.SetInfo
	for _, info := range infos {
		if info.Complete() && info.InFuture(now) {
			out = append(out, info)
		}
	}
	return out
}

// FutureDatedError says that info is dated in the future and what that means.
func FutureDatedError(info catalog.SetInfo) error {
	return problem.Errorf("The backup %s is dated %s, in the future: the clock of the PC that made it was wrong. RestoreSafe doesn't take keys or differentials from it and doesn't delete it with old backups.", info.Entry, info.Created().UTC().Format("2006-01-02 15:04 UTC")).WithRemedy("Check the clock of the PC that made it. Delete the backup if you don't need it; it can still be restored.")
}
