package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"echocast/internal/store"
)

func TestShortcutDefaultsAndPersistenceOfClearAll(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		name    string
		initial map[string]string
		size    int
	}{
		{"new", nil, 11},
		{"m1", map[string]string{"volumeUp": "ArrowUp", "volumeDown": "ArrowDown", "seekBack": "ArrowLeft", "seekForward": "ArrowRight"}, 11},
		{"cleared", map[string]string{}, 0},
		{"changed", map[string]string{"volumeUp": "KeyA"}, 1},
	} {
		p := filepath.Join(dir, c.name+".json")
		doc, err := store.Open(p, Settings{Schema: 1, Shortcuts: c.initial})
		if err != nil {
			t.Fatal(err)
		}
		if err := seedShortcuts(doc); err != nil {
			t.Fatal(err)
		}
		if v := doc.Read(); len(v.Shortcuts) != c.size || v.ShortcutSeed != 1 {
			t.Fatalf("%v", v.Shortcuts)
		}
		if _, err := doc.Edit(func(p *Settings) error { p.Shortcuts = map[string]string{}; return nil }); err != nil {
			t.Fatal(err)
		}
		doc, err = store.Open(p, defaults())
		if err != nil {
			t.Fatal(err)
		}
		if err := seedShortcuts(doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Read().Shortcuts) != 0 {
			t.Fatal("Clear All was overwritten")
		}
	}
}

func TestEditSettingsRejectsTabAndDeduplicatesRootPaths(t *testing.T) {
	s := localFixture(t, Config{}, nil)
	rev := s.settings.Read().Revision
	hdr := map[string]string{"Origin": "http://localhost", "X-EchoCast-CSRF": s.csrf}
	res := runRequest(s, "PATCH", api+"/settings", "localhost", "127.0.0.1:8000", hdr, map[string]any{
		"expected_revision": rev,
		"shortcuts":         map[string]string{"play": "Tab"},
	})
	if res.Code != 400 {
		t.Fatalf("expected 400 for Tab shortcut, got %d %s", res.Code, res.Body.String())
	}
	outDir := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	res = runRequest(s, "PATCH", api+"/settings", "localhost", "127.0.0.1:8000", hdr, map[string]any{
		"expected_revision": rev,
		"roots": []map[string]any{
			{"id": "rootfirst", "path": outDir, "permissions": []string{"list", "read-media"}},
			{"id": "rootsecond", "path": outDir + string(filepath.Separator), "permissions": []string{"list", "create-output"}},
		},
	})
	if res.Code != 200 {
		t.Fatalf("expected 200 merging duplicate root path, got %d %s", res.Code, res.Body.String())
	}
	var updated Settings
	if err := json.Unmarshal(res.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if len(updated.Roots) != 1 {
		t.Fatalf("expected 1 deduplicated root, got %d: %+v", len(updated.Roots), updated.Roots)
	}
	if updated.Roots[0].ID != "rootfirst" {
		t.Fatalf("expected original id rootfirst, got %q", updated.Roots[0].ID)
	}
	for _, perm := range []string{"list", "read-media", "create-output"} {
		if !slices.Contains(updated.Roots[0].Permissions, perm) {
			t.Fatalf("missing merged permission %q in %v", perm, updated.Roots[0].Permissions)
		}
	}
	redacted := redactNote("bare sess-secret and csrf-secret at D:\\Portable\\EchoCast\\data\\file", "refresh-tok", "sess-secret", "csrf-secret", `D:\Portable\EchoCast\data`)
	for _, leaked := range []string{"sess-secret", "csrf-secret", `D:\Portable\EchoCast\data`} {
		if slices.Contains([]string{redacted}, leaked) || len(redacted) == 0 || func() bool {
			for i := 0; i+len(leaked) <= len(redacted); i++ {
				if redacted[i:i+len(leaked)] == leaked {
					return true
				}
			}
			return false
		}() {
			t.Fatalf("redactNote leaked %q in %q", leaked, redacted)
		}
	}
}
