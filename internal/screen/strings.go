package screen

// The texts of the window that the controls have from the start.
const (
	Title         = "MountSafe"
	ChooseTitle   = "Open a backup"
	ChooseIntro   = "MountSafe shows a RestoreSafe backup as a drive in Windows Explorer. It never changes a backup."
	DirectoryName = "Backup directory"
	RunsName      = "Backups"
	FoldersName   = "Folders to open"
	LetterName    = "Drive"
	ProgressName  = "Progress"
	FilesName     = "Files to know about"

	ButtonBrowse   = "&Browse…"
	ButtonRefresh  = "&Refresh"
	ButtonAll      = "Select &all"
	ButtonNone     = "&Deselect all"
	ButtonOpen     = "&Open"
	ButtonCancel   = "Cancel"
	ButtonDownload = "&Get WinFsp…"
	ButtonShow     = "&Show in Explorer"
	ButtonClose    = "&Close backup"
	ButtonAbout    = "About MountSafe"
	ButtonWinFsp   = "WinFsp on GitHub"
	ButtonOK       = "OK"

	PickDirectory = "Choose the backup directory of RestoreSafe"

	// DownloadPage is WinFsp's own page, WinFspPage its repository.
	DownloadPage = "https://winfsp.dev/rel/"
	WinFspPage   = "https://github.com/winfsp/winfsp"
)

// Titles of the columns.
var (
	RunColumns    = []string{"Backup", "Folders", "Size", "Note"}
	FolderColumns = []string{"Folder", "Type", "Size", "Note"}
	FileColumns   = []string{"File", "What happened"}
)

const (
	noDirectory     = "None chosen"
	chooseDirectory = "Choose the backup directory with Browse."
	noBackups       = "There are no backups in this directory."
	reading         = "Reading the backup directory…"
	finds           = "Looking for the files of the backup…"
	unlocks         = "Unlocking the backup. With a password this takes a few seconds…"
	readsLists      = "Reading the file lists: %s (%d of %d)…"
	showsDrive      = "Showing the drive…"
	cancels         = "Cancelling…"
	closes          = "Closing the backup…"
	notUsable       = "This backup can't be opened. The list of folders says why."
	tickOne         = "Tick at least one folder."
	noLetter        = "No drive letter is free. Disconnect a drive first."
	runBad          = "Can't be opened"
	runPartlyBad    = "%d of %d folders can't be opened"
	kindFull        = "Full"
	kindDiff        = "Differential"
	driveLabel      = "Backup 2006-01-02 15.04"

	configFailed = "MountSafe can't take the backup directory from the config.yaml beside it. %s"

	driverMissing  = "WinFsp isn't installed. MountSafe needs this free driver to show a drive. Install it, then come back to this window."
	driverOutdated = "WinFsp %d.%d is installed, but MountSafe needs %d.%d or newer, which closes security holes. Install the new version, then come back to this window."
	driverFailed   = "WinFsp can't be used: %v. Install it again, then come back to this window."

	openTitle   = "The backup is open on %s"
	openLine    = "Backup of %s: %s (%s, %s)"
	oneFile     = "1 file"
	manyFiles   = "%s files"
	protects    = "The drive can only be read. RestoreSafe can't clean up or delete this backup until you close it."
	failedOne   = "1 file couldn't be read. The list says why."
	failedMany  = "%s files couldn't be read. The list says why."
	skippedOne  = "1 file isn't on the drive: the backup couldn't read it."
	skippedMany = "%s files aren't on the drive: the backup couldn't read them."
	unnamedOne  = "1 file or folder isn't on the drive: Windows can't open its name."
	unnamedMany = "%s files or folders aren't on the drive: Windows can't open their names."
	staleOne    = "1 file is older than the backup: it couldn't be read then, so its previous version is on the drive."
	staleMany   = "%s files are older than the backup: they couldn't be read then, so their previous versions are on the drive."
	whatFailed  = "Couldn't be read: %s"
	whatSkipped = "Not in the backup: %s"
	whatUnnamed = "Not on the drive: %s"
	whatStale   = "Older version"

	closeTitle = "Close the backup while files are open?"
	closeText  = "Programs still use these files on the drive:\n\n%s\n\nThey lose access to them when the drive disappears."
	closeYes   = "Close anyway"
	closeNo    = "Keep it open"
	moreFile   = "and 1 more"
	moreFiles  = "and %s more"

	aboutText = "Shows backups of RestoreSafe as a drive that can only be read.\n\nCopyright (C) 2026 phsc84 and contributors\nLicence: GNU General Public License 3.0\n\n" +
		"MountSafe uses:\nWinFsp - Windows File System Proxy, Copyright (C) Bill Zissimopoulos\nhttps://github.com/winfsp/winfsp"
)
