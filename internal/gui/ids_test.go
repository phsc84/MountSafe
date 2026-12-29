package gui

import (
	"os"
	"regexp"
	"strconv"
	"testing"
)

// TestControlIDs keeps the control IDs of the window's test equal to the
// code's.
func TestControlIDs(t *testing.T) {
	ids := map[string]int{
		"Browse": idBrowse, "Refresh": idRefresh, "Runs": idRuns, "Folders": idFolders, "Letter": idLetter, "Open": idOpen,
		"Cancel": idCancel, "Download": idDownload, "About": idAbout, "Status": idStatus, "All": idAll, "None": idNone, "Split": idSplit, "Progress": idProgress,
		"Show": idShow, "Close": idClose, "Files": idFiles, "OpenTitle": idOpenTitle,
	}
	data, err := os.ReadFile("../../scripts/gui-test/Smoke-Open.ps1")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^  (\w+) += (\d+)\r?$`).FindAllSubmatch(data, -1)
	for _, m := range found {
		if n, _ := strconv.Atoi(string(m[2])); ids[string(m[1])] != n {
			t.Errorf("%s is %d in the script, %d in the code", m[1], n, ids[string(m[1])])
		}
	}
	if len(found) != len(ids) {
		t.Errorf("the script has %d IDs, the test %d", len(found), len(ids))
	}
}

// TestRememberedDrives: a letter Windows keeps for a network drive isn't
// offered. It only reads what this user has.
func TestRememberedDrives(t *testing.T) {
	if used := rememberedDrives(); used>>26 != 0 {
		t.Errorf("letters that don't exist: %b", used)
	}
	for _, l := range freeLetters() {
		if _, err := os.Stat(l + `\`); err == nil {
			t.Errorf("%s is offered but in use", l)
		}
	}
}
