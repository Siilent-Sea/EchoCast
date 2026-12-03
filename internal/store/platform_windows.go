package store

import (
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func lockFile(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}
func ownerSecurity(inherit string) (windows.SecurityAttributes, error) {
	var sa windows.SecurityAttributes
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return sa, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return sa, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;" + inherit + ";FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return sa, err
	}
	return windows.SecurityAttributes{SecurityDescriptor: sd, Length: uint32(unsafe.Sizeof(sa))}, nil
}

func privateTemp(dir string) (*os.File, error) {
	sa, err := ownerSecurity("")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ".write-"+ID())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}
func replace(old, next string) error {
	var err error
	for i := 0; i < 6; i++ {
		err = os.Rename(old, next)
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(time.Duration(20<<i) * time.Millisecond)
	}
	return err
}
func syncDir(string) error { return nil }

func privateProfileDir(parent string) (string, error) {
	dir := filepath.Join(parent, ".echocast-migration-"+ID())
	return dir, createPrivateDir(dir)
}

func createPrivateDir(dir string) error {
	sa, err := ownerSecurity("OICI")
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(name, &sa)
}

func publishProfile(staged, destination string) error {
	from, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	// Omitting REPLACE_EXISTING protects any directory created during copying.
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
