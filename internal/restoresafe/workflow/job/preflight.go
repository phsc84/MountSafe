package job

import (
	"fmt"

	"github.com/phsc84/mountsafe/internal/restoresafe/config"
	"github.com/phsc84/mountsafe/internal/restoresafe/format/container"
	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
	"github.com/phsc84/mountsafe/internal/restoresafe/workflow/interact"
)

// ValidatePreflightItems returns an error when one or more items fail a
// caller-supplied validity check: one, or many with %d for their number, and
// what the user does about it.
func ValidatePreflightItems[T any](items []T, hasError func(T) bool, one, many, remedy string) error {
	invalid := 0
	for _, item := range items {
		if hasError(item) {
			invalid++
		}
	}
	switch invalid {
	case 0:
		return nil
	case 1:
		return problem.New(one).WithRemedy(remedy)
	}
	return problem.Errorf(many, invalid).WithRemedy(remedy)
}

// AuthRows returns the preflight's Authentication field and, when a YubiKey
// is required, whether it is connected. action is the operation label
// ("backup", "restore", "verification").
func AuthRows(authLabel string, requiresYubiKey bool, action string, checkYubiKeyConnected func() error) []interact.Row {
	rows := []interact.Row{interact.Field("Authentication", authLabel)}
	if !requiresYubiKey {
		return rows
	}
	if err := checkYubiKeyConnected(); err != nil {
		return append(rows, interact.Item(interact.StatusWarn, fmt.Sprintf("YubiKey not connected. Connect it before you start the %s.", action)))
	}
	return append(rows, interact.Item(interact.StatusOK, fmt.Sprintf("YubiKey connected. Keep it connected for the %s.", action)))
}

// UnlockPlan describes how ks is unlocked: its regular way and whether the
// recovery code opens it too.
func UnlockPlan(ks *container.KeySet) interact.UnlockPlan {
	mode := ks.AuthMode
	return interact.UnlockPlan{
		Password:     mode != config.AuthModeYubiKey,
		YubiKey:      mode.UsesYubiKey(),
		RecoveryCode: ks.HasSlotType(container.SlotRecovery),
	}
}
