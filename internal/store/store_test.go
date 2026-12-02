package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

type record struct {
	Schema   int `json:"schema_version"`
	Revision int `json:"revision"`
}

func TestProfileRevisionBackupAndLock(t *testing.T) {
	profile, err := OpenProfile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	if _, err := OpenProfile(filepath.Join(profile.Dir, ".")); !errors.Is(err, ErrLocked) {
		t.Fatalf("second profile: %v", err)
	}
	path := filepath.Join(profile.Dir, "config.json")
	doc, err := Open(path, record{Schema: 1})
	if err != nil {
		t.Fatal(err)
	}
	var passed, conflicts atomic.Int32
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() {
			_, err := doc.Edit(func(next *record) error {
				if next.Revision != 0 {
					return ErrConflict
				}
				next.Revision++
				return nil
			})
			switch {
			case err == nil:
				passed.Add(1)
			case errors.Is(err, ErrConflict):
				conflicts.Add(1)
			default:
				t.Errorf("edit: %v", err)
			}
		})
	}
	group.Wait()
	if passed.Load() != 1 || conflicts.Load() != 19 || doc.Read().Revision != 1 {
		t.Fatalf("accepted=%d conflicts=%d revision=%d", passed.Load(), conflicts.Load(), doc.Read().Revision)
	}
	if _, err := doc.Edit(func(next *record) error { next.Revision++; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	recovered, err := Open(path, record{Schema: 1})
	if err != nil || recovered.Read().Revision != 1 {
		t.Fatalf("backup recovery: %v", err)
	}
	quarantined, _ := filepath.Glob(path + ".bak.*")
	if len(quarantined) != 1 {
		t.Fatalf("quarantine count = %d", len(quarantined))
	}
	if err := Atomic(path, record{Schema: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, record{Schema: 1}); !errors.Is(err, ErrSchema) {
		t.Fatalf("newer schema: %v", err)
	}
}

func TestRootContainmentAndTemplateComponents(t *testing.T) {
	parent := t.TempDir()
	granted := filepath.Join(parent, "granted")
	data := filepath.Join(parent, "profile")
	for _, path := range []string{granted, data} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(data, "protected"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(granted, "readable.wav"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(granted, "credentials.json"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(data, filepath.Join(granted, "link")); err != nil {
		t.Fatal(err)
	}
	root := RootGrant{ID: "test", Path: granted, Permissions: []string{"list", "read-media"}}
	for _, name := range []string{"../profile/protected", "link/protected", "credentials.json", fmt.Sprintf("%s/protected", data)} {
		if file, err := root.Open(data, name, "read-media"); err == nil {
			file.Close()
			t.Errorf("not contained: %q", name)
		}
	}
	if file, err := root.Open(data, "readable.wav", "read-media"); err != nil {
		t.Fatal(err)
	} else {
		file.Close()
	}
	if err := (RootGrant{Path: parent}).Validate(data); !errors.Is(err, ErrRoot) {
		t.Fatalf("overlapping grant: %v", err)
	}
	for raw, want := range map[string]string{"CON.txt": "_CON.txt", "LPT9": "_LPT9", "../bad\\name? ": "__bad_name_", "...": "_", "ok": "ok"} {
		if got := Component(raw); got != want {
			t.Errorf("Component(%q)=%q want %q", raw, got, want)
		}
	}
}

func TestCanonicalRootAndMissingLeafThroughAliases(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "actual")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(alias, "private", "profile")
	if err := (RootGrant{Path: real}).Validate(data); !errors.Is(err, ErrRoot) {
		t.Fatalf("canonical grant overlaps missing profile: %v", err)
	}
	resolved, err := canonicalPath(data)
	canonicalReal, realErr := filepath.EvalSymlinks(real)
	if err != nil || realErr != nil || resolved != filepath.Join(canonicalReal, "private", "profile") {
		t.Fatalf("canonical missing suffix: %q (%v)", resolved, err)
	}
	external := filepath.Join(dir, "external")
	if err := os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(real, "escape")); err != nil {
		t.Fatal(err)
	}
	root := RootGrant{Path: alias, Permissions: []string{"create-output"}}
	separate := filepath.Join(dir, "private-profile")
	if _, err := root.Output(separate, "escape/new", true); !errors.Is(err, ErrRoot) {
		t.Fatalf("output path traversed external alias: %v", err)
	}
	if _, err := os.Stat(filepath.Join(external, "new")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external directory mutated: %v", err)
	}
	if target, err := root.Output(separate, "new/nested", true); err != nil {
		t.Fatal(err)
	} else {
		target.Close()
	}
	if err := os.Symlink(filepath.Join(external, "absent"), filepath.Join(real, "dangling")); err != nil {
		t.Fatal(err)
	}
	if _, err := canonicalPath(filepath.Join(real, "dangling", "leaf")); err == nil {
		t.Fatal("accepted dangling symlink as a missing component")
	}
}

func TestCredentialsRecoveryDoesNotRestoreLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	creds, err := OpenCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := creds.Edit(func(c *Credentials) error {
		c.AccountGen = 1
		c.Session = "fixture"
		c.CSRF = "fixture"
		c.Buvid3 = "device"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := creds.Edit(func(c *Credentials) error { c.AccountGen = 2; c.Session = ""; c.CSRF = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenCredentials(path)
	if err != nil {
		t.Fatal(err)
	}
	snap := recovered.Read()
	if snap.AccountGen != 2 || snap.Session != "" || snap.CSRF != "" || snap.Buvid3 != "device" {
		t.Fatal("recovery restored revoked account or lost device identity")
	}
}
