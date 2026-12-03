//go:build !windows

package store

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
)

func lockFile(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}
func replace(old, next string) error           { return os.Rename(old, next) }
func privateTemp(dir string) (*os.File, error) { return os.CreateTemp(dir, ".write-*") }
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func privateProfileDir(parent string) (string, error) {
	return os.MkdirTemp(parent, ".echocast-migration-")
}

func createPrivateDir(dir string) error { return os.Mkdir(dir, 0700) }

func publishProfile(staged, destination string) error {
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return os.ErrExist
	}
	return os.Rename(staged, destination)
}
