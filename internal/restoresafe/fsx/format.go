package fsx

import (
	"fmt"
	"strings"

	"github.com/phsc84/mountsafe/internal/restoresafe/problem"
)

// FormatBytesBinary formats bytes using 1024-based steps with user-friendly
// labels (KB, MB, GB, ...).
func FormatBytesBinary(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}

	div := float64(unit)
	exp := 0
	for n := bytes / unit; n >= unit; n /= unit {
		exp++
		div *= unit
	}

	labels := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	if exp >= len(labels) {
		exp = len(labels) - 1
	}

	return fmt.Sprintf("%.2f %s", float64(bytes)/div, labels[exp])
}

// InsufficientBackupSpace returns the error of a backup whose estimated size
// exceeds the free space of the backup directory.
func InsufficientBackupSpace(neededBytes, availableBytes uint64) error {
	return problem.Errorf("Not enough free space for the backup: %s needed, %s free.", FormatBytesBinary(neededBytes), FormatBytesBinary(availableBytes)).
		WithRemedy("Free up space, or choose another backup directory.")
}

// InsufficientRestoreSpace returns the error of a restore whose data exceeds
// the free space of the destination.
func InsufficientRestoreSpace(neededBytes, availableBytes uint64) error {
	return problem.Errorf("Not enough free space for the restore: %s needed, %s free.", FormatBytesBinary(neededBytes), FormatBytesBinary(availableBytes)).
		WithRemedy("Free up space, or choose another destination.")
}

// IsSpaceInsufficient reports whether the estimated byte count exceeds available free bytes.
// Returns false when estimatedBytes is zero or negative (unknown estimate).
func IsSpaceInsufficient(estimatedBytes int64, freeBytes uint64) bool {
	return estimatedBytes > 0 && uint64(estimatedBytes) > freeBytes
}

// FormatMemory words an amount of memory, in GB with at most one decimal:
// "4 GB", "5.9 GB".
func FormatMemory(bytes uint64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(bytes)/gib), ".0") + " GB"
}
