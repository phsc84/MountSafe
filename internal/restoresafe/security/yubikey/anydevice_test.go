//go:build windows

package yubikey

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The device lookups run on whatever devices the PC has: a CI machine has no
// YubiKey, so without these tests nothing would run them there.

func TestDeviceLookupsOnTheDevicesOfThisPC(t *testing.T) {
	t.Parallel()
	set, err := windows.SetupDiGetClassDevsEx(nil, "", 0, windows.DIGCF_PRESENT|windows.DIGCF_ALLCLASSES, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	checked := 0
	for i := 0; ; i++ {
		data, err := set.EnumDeviceInfo(i)
		if err == windows.ERROR_NO_MORE_ITEMS {
			break
		}
		if err != nil {
			continue
		}
		id, err := set.DeviceInstanceID(data)
		if err != nil {
			continue
		}
		checked++
		if got := deviceID(data.DevInst); !strings.EqualFold(got, id) {
			t.Errorf("deviceID = %q, want %q", got, id)
		}
		if p := strings.ToUpper(usbParent(data.DevInst)); p != "" && (!strings.HasPrefix(p, `USB\`) || strings.Contains(p, "&MI_")) {
			t.Errorf("usbParent of %s = %q, want a whole USB device", id, p)
		}
	}
	if checked == 0 {
		t.Fatal("no device found")
	}
	if id, p := deviceID(0), usbParent(0); id != "" || p != "" {
		t.Errorf("a device that doesn't exist: %q, parent %q", id, p)
	}
}

func TestOpenForWriteReportsWhetherWindowsGrantsIt(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "device")
	if err := openForWrite(path); err == nil {
		t.Error("a path that doesn't exist opened")
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := openForWrite(path); err != nil {
		t.Errorf("a writable file: %v", err)
	}
	// The handle is closed again: the file can be deleted.
	if err := os.Remove(path); err != nil {
		t.Error(err)
	}
	if err := openForWrite("a\x00b"); err == nil {
		t.Error("a path with a NUL byte opened")
	}
}

// Not parallel: it replaces what Windows reports.
func TestCheckConnectedAsksWindowsAndTheDevices(t *testing.T) {
	stubDiagnose(t, yubiKey5("1"), nil, webauthnMinAPIVersion, nil)
	if err := CheckConnected(); err != nil {
		t.Errorf("a connected YubiKey: %v", err)
	}
	stubDiagnose(t, nil, nil, webauthnMinAPIVersion, nil)
	if err := CheckConnected(); err != ErrNotConnected {
		t.Errorf("no YubiKey: %v", err)
	}
	stubDiagnose(t, yubiKey5("1"), nil, webauthnMinAPIVersion-1, nil)
	if err := CheckConnected(); err == nil || !strings.Contains(err.Error(), "Windows 11") {
		t.Errorf("a Windows without the API: %v", err)
	}
}

func TestErrorsNameWhatWindowsReported(t *testing.T) {
	t.Parallel()
	e := &HRESULTError{Op: "WebAuthNAuthenticatorGetAssertion", Code: 0x80090029}
	if e.Error() != "WebAuthNAuthenticatorGetAssertion: HRESULT 0x80090029" || e.Words() != "Windows reported the error 0x80090029" {
		t.Errorf("error %q, in a message %q", e.Error(), e.Words())
	}
	if got := SeveralError(2).Error(); !strings.HasPrefix(got, "2 YubiKeys are connected.") {
		t.Errorf("several YubiKeys: %q", got)
	}
}
