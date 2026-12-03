package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CopyProfile publishes a verified sibling directory in one rename. The
// caller must keep the source profile locked and quiesce its writers first.
func CopyProfile(source, destination string) error {
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(destination))
	if err != nil {
		return err
	}
	destination = filepath.Join(parent, filepath.Base(destination))
	rel, err := filepath.Rel(source, destination)
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return errors.New("portable destination overlaps profile")
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return errors.New("portable destination is occupied")
	}
	staged, err := privateProfileDir(parent)
	if err != nil {
		return err
	}
	defer os.RemoveAll(staged)

	err = filepath.WalkDir(source, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == source {
			return err
		}
		rel, err := filepath.Rel(source, name)
		if err != nil {
			return err
		}
		switch filepath.ToSlash(rel) {
		case "instance.json", ".lock":
			return nil
		case "cache/updates", "cache/replay":
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return os.Mkdir(filepath.Join(staged, rel), 0700)
		}
		if !entry.Type().IsRegular() {
			return errors.New("profile contains a link or unsupported file")
		}
		return copyProfileFile(name, filepath.Join(staged, rel), rel)
	})
	if err != nil {
		return err
	}
	return publishProfile(staged, destination)
}

func copyProfileFile(source, destination, relative string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, digest), in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	copied, err := os.Open(destination)
	if err != nil {
		return err
	}
	defer copied.Close()
	check := sha256.New()
	if _, err := io.Copy(check, copied); err != nil {
		return err
	}
	if !bytes.Equal(check.Sum(nil), digest.Sum(nil)) {
		return errors.New("profile copy verification failed")
	}
	p := filepath.ToSlash(relative)
	if p == "config.json" || p == "credentials.json" || strings.HasPrefix(p, "store/") && strings.HasSuffix(p, ".json") {
		if _, err := copied.Seek(0, io.SeekStart); err != nil {
			return err
		}
		decoder := json.NewDecoder(copied)
		if decoder.Decode(new(json.RawMessage)) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			return errors.New("profile contains unreadable JSON")
		}
	}
	return nil
}
