package ffmpeg

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishToolsRollsBackFirstToolWhenSecondRenameFails(t *testing.T) {
	root, err := openManagedDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("stage", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{binaryName("ffmpeg"), binaryName("ffprobe")} {
		if err := root.WriteFile(name, []byte("old "+name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	a, b := binaryName("ffmpeg"), binaryName("ffprobe")
	if err := root.WriteFile(filepath.Join("stage", a), []byte("new "+a), 0755); err != nil {
		t.Fatal(err)
	}
	if err := publishTools(root, "stage"); !errors.Is(err, errPublish) || errors.Is(err, errRollback) {
		t.Fatalf("publish failure: %v", err)
	}
	for _, name := range []string{a, b} {
		if data, err := root.ReadFile(name); err != nil || string(data) != "old "+name {
			t.Fatalf("rollback %s: %q, %v", name, data, err)
		}
	}
}
func TestManagedInstallRejectsSymlinkDirectory(t *testing.T) {
	profile, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(profile, "bin")); err != nil {
		t.Skipf("profile symlink unsupported: %v", err)
	}
	if root, err := openManagedDirectory(profile); err == nil {
		root.Close()
		t.Fatal("accepted linked bin")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("touched external directory: %v %v", entries, err)
	}
}
