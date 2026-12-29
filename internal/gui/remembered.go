package gui

import (
	"golang.org/x/sys/windows/registry"
)

// rememberedDrives has a bit for each letter of a network drive that Windows
// connects again at the next sign-in; A is the lowest.
func rememberedDrives() (used uint32) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Network`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return 0
	}
	defer k.Close() //nolint:errcheck
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return 0
	}
	for _, n := range names {
		if len(n) != 1 {
			continue
		}
		if c := n[0] &^ 0x20; c >= 'A' && c <= 'Z' {
			used |= 1 << (c - 'A')
		}
	}
	return used
}
