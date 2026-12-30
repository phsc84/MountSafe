package interact

// Code identifies a problem independently of its wording, so a frontend can
// choose its own text and the action that fixes it. Codes are stable: they
// are part of the contract between the workflows and the frontend.
type Code string

// Problems of the configuration, the folders and the backup directory, found
// by the health check or a preflight.
const (
	CodeConfigInvalid        Code = "CONFIG_INVALID"
	CodeBackupDirUnreachable Code = "BACKUP_DIR_UNREACHABLE"
	CodeBackupDirNotWritable Code = "BACKUP_DIR_NOT_WRITABLE"
	CodeBackupDirNotLocked   Code = "BACKUP_DIR_NOT_LOCKED"
	CodeSourceMissing        Code = "SOURCE_MISSING"
	CodeSourceInvalid        Code = "SOURCE_INVALID"
	CodeSourceDuplicate      Code = "SOURCE_DUPLICATE"
	CodeSourceNested         Code = "SOURCE_NESTED" // inside another source: backed up twice
	CodeFolderNotBackedUp    Code = "FOLDER_NOT_BACKED_UP"
	CodeArgon2NotAdvised     Code = "ARGON2_BELOW_RECOMMENDED" // new keys can be created, but shouldn't
	CodeArgon2OutOfRange     Code = "ARGON2_OUT_OF_RANGE"      // no new keys can be created
	CodeNewKeysMemory        Code = "NEW_KEYS_MEMORY"          // new keys need more memory than usual
	CodeMemoryInsufficient   Code = "MEMORY_INSUFFICIENT"      // this PC is too small for new keys
	CodeConfigAdjusted       Code = "CONFIG_ADJUSTED"          // a setting used with a safe value
	CodeYubiKeyNotConnected  Code = "YUBIKEY_NOT_CONNECTED"
	CodeYubiKeysConnected    Code = "YUBIKEYS_CONNECTED" // more than one: no backup
	CodeNewKeysNeeded        Code = "NEW_KEYS_NEEDED"
	CodeOverdue              Code = "OVERDUE"
	CodeSpaceLow             Code = "SPACE_LOW"
	CodeLegacyBackups        Code = "LEGACY_1X"
	CodeLeftoverTempFiles    Code = "LEFTOVER_TMP"
	CodeVerifyFailed         Code = "VERIFY_FAILED"
	CodeSkippedFiles         Code = "SKIPPED_FILES"
	CodeIncompleteNewest     Code = "INCOMPLETE_NEWEST"
	CodeIncompleteOlder      Code = "INCOMPLETE_OLDER"
	CodeBaseMissing          Code = "BASE_MISSING"
	CodeSetIncomplete        Code = "SET_INCOMPLETE"
	CodeSetFutureDate        Code = "SET_FUTURE_DATE" // dated more than a day after the clock
	CodeSpaceInsufficient    Code = "SPACE_INSUFFICIENT"
	CodeSpaceEstimateOnly    Code = "SPACE_ESTIMATE_ONLY"
	CodePartLimit            Code = "PART_LIMIT"
	CodeFreeSpaceUnknown     Code = "FREE_SPACE_UNKNOWN"
	CodeRestoreTargetExists  Code = "RESTORE_TARGET_EXISTS"
	CodeRestoreTargetInvalid Code = "RESTORE_TARGET_INVALID"
	CodeRestoreTimesRounded  Code = "RESTORE_TIMES_ROUNDED"  // FAT32 or exFAT destination
	CodeRestoreFileTooLarge  Code = "RESTORE_FILE_TOO_LARGE" // 4 GiB or more for FAT32
	// CodeRestoreSpaceUncertain is a differential that may not fit.
	CodeRestoreSpaceUncertain Code = "RESTORE_SPACE_UNCERTAIN"
)
