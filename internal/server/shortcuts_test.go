package server

import (
	"path/filepath"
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
