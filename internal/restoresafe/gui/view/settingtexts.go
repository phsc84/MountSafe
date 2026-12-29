package view

// The dialog about an out-of-date configuration file, and the same
// explanations in the configuration editor (GUI spec ST-10, ST-17).
const (
	noticeTitle           = "%s is out of date"
	retiredHeading        = "No longer used"
	missingHeading        = "Missing, so the default applies"
	missingDefault        = ": %s"
	missingNone           = "none"
	raisedHeading         = "Recommended value raised"
	raisedLine            = "%d is recommended now, your file has %d."
	noticeQuestion        = "What do you want to do?"
	choiceUpdate          = "Update"
	choiceUpdateDoes      = "Removes what is no longer used, adds what is missing, and keeps a copy of the old file."
	choiceEdit            = "Edit"
	choiceEditDoes        = "Changes nothing yet: opens the file, with this explanation beside it."
	choiceLater           = "Not now"
	choiceLaterDoes       = "Changes nothing. RestoreSafe asks again at the next start."
	updatedCopy           = "Updated. The previous file is saved as %s. Use it if you go back to an older version of RestoreSafe."
	notUpdatedInstruction = "%s wasn't changed"
	notUpdatedLine        = "RestoreSafe uses the settings as they are."
	buttonOK              = "OK"
	hintsTitle            = "What to update"
	hintsNone             = "Every setting is up to date."
)

// retiredTexts say what the end of a setting means for the user and what to
// do about it. Every retired setting has one.
var retiredTexts = map[string]string{
	"io_diagnostics": "Set log_level to \"debug\" if you want the I/O diagnostics.",
	"yubikey_spare":  "Keys have one YubiKey now, and a recovery code in case you lose it. If you used a spare YubiKey, only RestoreSafe 2.0 opens the backups with those keys: keep it for them.",
}

// settingTexts say in one sentence what a setting does. Every setting with a
// default has one, and so has every block.
var settingTexts = map[string]string{
	"split_size_mb":                             "The largest size of a backup file, in MB.",
	"retention_keep":                            "How many full backups, with their differentials, are kept for each folder. 0 keeps all.",
	"differential":                              "Backups that store only what changed since the last full backup.",
	"differential.enabled":                      "Whether RestoreSafe creates differential backups.",
	"differential.full_backup_interval_days":    "After how many days a new full backup is created.",
	"differential.max_size_percent":             "At which size of a differential, in percent of its full backup, a new full backup is created.",
	"differential.retention_keep_differentials": "How many differentials are kept for each full backup. 0 keeps all.",
	"exclude":             "Files and folders to leave out of every backup.",
	"on_unreadable_file":  "What happens when a file can't be read: \"fail\" ends the backup of its folder, \"skip\" goes on with a warning.",
	"log_level":           "How much the log says: \"info\" or \"debug\".",
	"verify_after_backup": "Whether each new backup is verified right away.",
	"reminder_days":       "After how many days without a backup RestoreSafe reminds you while it is open. 0 turns this off.",
	"authentication_mode": "How backups are unlocked: 1 with a password, 2 with password and YubiKey, 3 with a YubiKey only.",
	"recovery_code":       "Whether new keys get a recovery code. With a YubiKey, they always do.",
	"password_min_length": "The least length of a password for new keys.",
	"argon2":              "How much each guess of a password costs an attacker, for new keys only.",
	"argon2.time":         "Passes over the memory, for new keys only.",
	"argon2.memory_mb":    "Memory for unlocking, in MB, for new keys only.",
	"argon2.threads":      "Threads used for unlocking, for new keys only.",
}

// raisedTexts say what to do about a setting whose recommended value a later
// version raised.
var raisedTexts = map[string]string{
	"argon2.memory_mb": "It makes guessing your password harder. Raise it if every PC that restores your backups has at least 8 GB of memory. It applies when you create new keys.",
}
