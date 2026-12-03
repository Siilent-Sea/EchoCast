package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifiedProfileMigration(t *testing.T) {
	root := t.TempDir()
	legacy, data := filepath.Join(root, "legacy"), filepath.Join(root, "data")
	p, err := OpenProfile(legacy)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	files := map[string]string{
		"config.json":          `{"schema_version":1,"channels":[{"uid":"123"}]}`,
		"credentials.json":     `{"schema_version":1,"SESSDATA":"fixture"}`,
		"credentials.json.bak": `{"schema_version":1}`,
		"store/playlists.json": `{"schema_version":1,"lists":[{"id":"saved"}]}`,
		"instance.json":        "{}",
		"cache/updates/ticket": "obsolete",
		"feedback/report.json": "{}",
	}
	for name, content := range files {
		target := filepath.Join(legacy, name)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := CopyProfile(legacy, data); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		got, err := os.ReadFile(filepath.Join(legacy, name))
		if err != nil || string(got) != content {
			t.Fatalf("backup %s changed: %v", name, err)
		}
		got, err = os.ReadFile(filepath.Join(data, name))
		if name == "instance.json" || name == "cache/updates/ticket" {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("copied runtime state %s", name)
			}
		} else if err != nil || string(got) != content {
			t.Fatalf("copy %s: %v", name, err)
		}
	}
	if err := CopyProfile(legacy, data); err == nil {
		t.Fatal("migration overwrote existing portable data")
	}
}

func TestProfileMigrationRejectsDamagedJSONAndLinks(t *testing.T) {
	root := t.TempDir()
	legacy, data := filepath.Join(root, "legacy"), filepath.Join(root, "data")
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(legacy, "config.json")
	if err := os.WriteFile(config, []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CopyProfile(legacy, data); err == nil {
		t.Fatal("invalid JSON passed verification")
	}
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed migration published a destination")
	}
	if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(legacy, "link")); err == nil {
		if err := CopyProfile(legacy, data); err == nil {
			t.Fatal("migration copied a link")
		}
	}
	if leftovers, _ := filepath.Glob(filepath.Join(root, ".echocast-migration-*")); len(leftovers) != 0 {
		t.Fatal("failed migration left staging data")
	}
}
