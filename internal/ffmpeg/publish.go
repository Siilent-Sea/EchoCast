package ffmpeg

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

var (
	errStorage  = errors.New("cannot write media tools")
	errPublish  = errors.New("cannot replace media tools")
	errRollback = errors.New("cannot restore previous media tools")
)

func openManagedDirectory(dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("bin", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat("bin")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errStorage
	}
	return root.OpenRoot("bin")
}

// Both candidates are staged and probed before this short commit. The prior
// files are backed up first so a failed second rename can roll back the first.
func publishTools(bin *os.Root, stage string) error {
	names := [2]string{binaryName("ffmpeg"), binaryName("ffprobe")}
	var saved [2]bool
	for n, name := range names {
		info, err := bin.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxBinaryBytes {
			return errors.Join(errPublish, err)
		}
		if err := backupTool(bin, name, filepath.Join(stage, name+".previous"), info.Mode().Perm()); err != nil {
			return errors.Join(errPublish, err)
		}
		saved[n] = true
	}
	for n, name := range names {
		if err := bin.Rename(filepath.Join(stage, name), name); err != nil {
			for previous := n - 1; previous >= 0; previous-- {
				old := names[previous]
				var undo error
				if saved[previous] {
					undo = bin.Rename(filepath.Join(stage, old+".previous"), old)
				} else {
					undo = bin.Remove(old)
				}
				if undo != nil {
					return errors.Join(errRollback, err, undo)
				}
			}
			return errors.Join(errPublish, err)
		}
	}
	return nil
}

func backupTool(bin *os.Root, name, backup string, mode os.FileMode) error {
	if err := bin.Link(name, backup); err == nil {
		return nil
	}
	// Some local filesystems cannot create hard links.
	source, err := bin.Open(name)
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := bin.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	written, err := io.Copy(target, io.LimitReader(source, maxBinaryBytes+1))
	if err == nil && written > maxBinaryBytes {
		err = errPublish
	}
	if err == nil {
		err = target.Sync()
	}
	if closeErr := target.Close(); err == nil {
		err = closeErr
	}
	return err
}
