package container

import (
	"errors"
	"slices"

	"golang.org/x/sys/windows"
)

// ErrDrive is a cause of the error of a part file that its drive can't read
// back, as with a bad sector or a checksum of ReFS that doesn't match: the
// backup is damaged, although nothing of it was decrypted.
var ErrDrive = errors.New("The drive can't read the backup data")

// outOfReach are the errors of Windows that say nothing about the content of
// a file: its drive or server is gone, another program has it, or this user
// or PC can't read it now. Any other one counts as damage, which is the
// careful choice: the next backup is then a full one.
var outOfReach = []windows.Errno{
	windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_INVALID_DRIVE, windows.ERROR_DELETE_PENDING,
	windows.ERROR_ACCESS_DENIED, windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION, windows.ERROR_VIRUS_INFECTED, windows.ERROR_VIRUS_DELETED,
	windows.ERROR_TOO_MANY_OPEN_FILES, windows.ERROR_NOT_ENOUGH_MEMORY, windows.ERROR_OUTOFMEMORY, windows.ERROR_NO_SYSTEM_RESOURCES, windows.ERROR_COMMITMENT_LIMIT, windows.ERROR_NOT_ENOUGH_QUOTA,
	windows.ERROR_INVALID_HANDLE, windows.ERROR_OPERATION_ABORTED,
	// A drive that was pulled out or isn't ready.
	windows.ERROR_BAD_UNIT, windows.ERROR_NOT_READY, windows.ERROR_GEN_FAILURE, windows.ERROR_NO_SUCH_DEVICE, windows.ERROR_FILE_INVALID,
	windows.ERROR_MEDIA_CHANGED, windows.ERROR_NO_MEDIA_IN_DRIVE, windows.ERROR_DEVICE_NOT_CONNECTED, windows.ERROR_DEVICE_REMOVED,
	// The network.
	windows.ERROR_REM_NOT_LIST, windows.ERROR_BAD_NETPATH, windows.ERROR_NETWORK_BUSY, windows.ERROR_DEV_NOT_EXIST, windows.ERROR_ADAP_HDW_ERR, windows.ERROR_BAD_NET_RESP,
	windows.ERROR_UNEXP_NET_ERR, windows.ERROR_NETNAME_DELETED, windows.ERROR_NETWORK_ACCESS_DENIED, windows.ERROR_BAD_NET_NAME, windows.ERROR_SEM_TIMEOUT, windows.ERROR_VC_DISCONNECTED,
	windows.ERROR_NO_NET_OR_BAD_PATH, windows.ERROR_SESSION_CREDENTIAL_CONFLICT, windows.ERROR_NO_NETWORK, windows.ERROR_CONNECTION_REFUSED, windows.ERROR_GRACEFUL_DISCONNECT,
	windows.ERROR_CONNECTION_INVALID, windows.ERROR_NETWORK_UNREACHABLE, windows.ERROR_HOST_UNREACHABLE, windows.ERROR_PROTOCOL_UNREACHABLE, windows.ERROR_PORT_UNREACHABLE,
	windows.ERROR_REQUEST_ABORTED, windows.ERROR_CONNECTION_ABORTED, windows.ERROR_TIMEOUT,
	windows.ERROR_NO_LOGON_SERVERS, windows.ERROR_NO_SUCH_LOGON_SESSION, windows.ERROR_LOGON_FAILURE, windows.ERROR_ACCOUNT_RESTRICTION, windows.ERROR_PASSWORD_EXPIRED,
	// A file that is only in the cloud, or needs a part of Windows this PC lacks.
	windows.ERROR_CLOUD_FILE_PROVIDER_NOT_RUNNING, windows.ERROR_CLOUD_FILE_PROVIDER_TERMINATED, windows.ERROR_CLOUD_FILE_NETWORK_UNAVAILABLE, windows.ERROR_CLOUD_FILE_UNSUCCESSFUL,
	windows.ERROR_CLOUD_FILE_NOT_IN_SYNC, windows.ERROR_CLOUD_FILE_AUTHENTICATION_FAILED, windows.ERROR_CLOUD_FILE_ACCESS_DENIED, windows.ERROR_CLOUD_FILE_INSUFFICIENT_RESOURCES, windows.ERROR_CLOUD_FILE_IN_USE,
	windows.ERROR_CLOUD_FILE_REQUEST_ABORTED, windows.ERROR_CLOUD_FILE_REQUEST_CANCELED, windows.ERROR_CLOUD_FILE_REQUEST_TIMEOUT, windows.ERROR_CANT_ACCESS_FILE,
}

// partCause returns the cause of the error of a part file that can't be
// opened or read: err, with ErrDrive when err says so.
func partCause(err error) error {
	var no windows.Errno
	if !errors.As(err, &no) || slices.Contains(outOfReach, no) {
		return err
	}
	return errors.Join(ErrDrive, err)
}
