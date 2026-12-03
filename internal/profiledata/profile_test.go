package profiledata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsResolution(t *testing.T) {
	tests := []struct {
		name, marker, mode, reason                   string
		portable, readOnly, dataReadOnly, canMigrate bool
	}{
		{name: "fresh portable", mode: "portable", reason: "portable_new"},
		{name: "existing portable wins", marker: "config.json", portable: true, mode: "portable", reason: "portable_existing"},
		{name: "preserve config", marker: "config.json", mode: "local", reason: "legacy_preserved", canMigrate: true},
		{name: "preserve credential", marker: "credentials.json", mode: "local", reason: "legacy_preserved", canMigrate: true},
		{name: "preserve backup", marker: "config.json.bak", mode: "local", reason: "legacy_preserved", canMigrate: true},
		{name: "preserve store", marker: "store", mode: "local", reason: "legacy_preserved", canMigrate: true},
		{name: "read only executable", readOnly: true, mode: "local", reason: "executable_read_only"},
		{name: "read only with legacy", marker: "store", readOnly: true, mode: "local", reason: "legacy_read_only"},
		{name: "read only portable", portable: true, dataReadOnly: true, mode: "local", reason: "portable_unusable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			base, exeDir := filepath.Join(root, "AppData"), filepath.Join(root, "zip")
			legacy, data := filepath.Join(base, "EchoCast"), filepath.Join(exeDir, "data")
			for _, dir := range []string{exeDir, legacy} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.marker == "store" {
				if err := os.Mkdir(filepath.Join(legacy, tc.marker), 0700); err != nil {
					t.Fatal(err)
				}
			} else if tc.marker != "" {
				if err := os.WriteFile(filepath.Join(legacy, tc.marker), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.portable {
				if err := os.Mkdir(data, 0700); err != nil {
					t.Fatal(err)
				}
			}
			got := Resolve("", Hooks{Platform: "windows", Home: root,
				Getenv:     func(key string) string { return map[string]string{"LOCALAPPDATA": base}[key] },
				Executable: func() (string, error) { return filepath.Join(exeDir, "EchoCast.exe"), nil },
				Lstat:      os.Lstat,
				Writable:   func(dir string) bool { return !(dir == data && tc.dataReadOnly || dir == exeDir && tc.readOnly) },
			})
			want := legacy
			if tc.mode == "portable" {
				want = data
			}
			if got.Path != want || got.Mode != tc.mode || got.Reason != tc.reason || got.CanMigrate != tc.canMigrate {
				t.Fatalf("got %+v, want %s (%s, %s)", got, want, tc.mode, tc.reason)
			}
			if tc.canMigrate {
				if target, err := got.MigrationTarget(); err != nil || target != data {
					t.Fatalf("target %q: %v", target, err)
				}
				if err := os.Mkdir(data, 0700); err != nil {
					t.Fatal(err)
				}
				if _, err := got.MigrationTarget(); err == nil {
					t.Fatal("migration allowed over an existing destination")
				}
			}
		})
	}
}

func TestExplicitAndUnixResolution(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"ECHOCAST_DATA_DIR": "by-env"}
	h := Hooks{Platform: "windows", Home: home, Getenv: func(key string) string { return env[key] }}
	if got := Resolve("by-flag", h); got.Path != "by-flag" || got.Reason != "flag" {
		t.Fatalf("flag: %+v", got)
	}
	if got := Resolve("", h); got.Path != "by-env" || got.Reason != "environment" {
		t.Fatalf("environment: %+v", got)
	}
	delete(env, "ECHOCAST_DATA_DIR")
	h.Platform = "darwin"
	if got := Resolve("", h); got.Path != filepath.Join(home, "Library", "Application Support", "EchoCast") {
		t.Fatalf("macOS: %+v", got)
	}
	h.Platform = "linux"
	if got := Resolve("", h); got.Path != filepath.Join(home, ".local", "share", "echocast") {
		t.Fatalf("Linux: %+v", got)
	}
	env["XDG_DATA_HOME"] = filepath.Join(home, "xdg")
	if got := Resolve("", h); got.Path != filepath.Join(env["XDG_DATA_HOME"], "echocast") {
		t.Fatalf("XDG: %+v", got)
	}
}
