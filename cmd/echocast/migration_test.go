package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"echocast/internal/profiledata"
)

func waitInstanceAt(dir string, wait time.Duration) (instance, bool) {
	for until := time.Now().Add(wait); time.Now().Before(until); {
		if i, err := readInstance(dir); err == nil && verifyInstance(controlClient(i), i) {
			return i, true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return instance{}, false
}

func sendControl(i instance, route string) (int, error) {
	req, err := http.NewRequest("POST", i.address()+"/api/v1"+route, nil)
	if err != nil {
		return 0, err
	}
	if route == "/lifecycle/shutdown" {
		req.Header.Set("X-EchoCast-Control-Token", i.Token)
	}
	resp, err := controlClient(i).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func TestLegacyMigrationRebindsOriginalAddress(t *testing.T) {
	parent, local := t.TempDir(), t.TempDir()
	legacy := filepath.Join(local, "EchoCast")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	const saved = `{"schema_version":1,"shortcut_seed":1,"channels":[{"uid":"123","alias":"Saved Channel"}]}`
	if err := os.WriteFile(filepath.Join(legacy, "config.json"), []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	selection := profiledata.Resolve("", profiledata.Hooks{
		Platform: "windows", Getenv: func(key string) string {
			if key == "LOCALAPPDATA" {
				return local
			}
			return ""
		},
		Executable: func() (string, error) { return filepath.Join(parent, "EchoCast.exe"), nil },
		Lstat:      os.Lstat, Writable: profiledata.Writable,
	})
	options := serviceOptions{host: "127.0.0.1", noBrowser: true, smokeNoBrowser: true}
	done := make(chan error, 1)
	go func() {
		for {
			options.restarting = false
			if err := options.serve(&selection); err != nil || !options.restarting {
				done <- err
				return
			}
		}
	}()
	portable := filepath.Join(parent, "data")
	t.Cleanup(func() {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
			return
		default:
		}
		for _, dir := range []string{portable, legacy} {
			if i, err := readInstance(dir); err == nil {
				sendControl(i, "/lifecycle/shutdown")
			}
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("service failed to stop")
		}
	})
	old, ok := waitInstanceAt(legacy, 5*time.Second)
	if !ok {
		t.Fatal("legacy service did not start")
	}
	if status, err := sendControl(old, "/desktop/migrate-profile"); err != nil || status != 202 {
		t.Fatalf("migration response %d: %v", status, err)
	}
	next, ok := waitInstanceAt(portable, 8*time.Second)
	if !ok || next.Port != old.Port || next.ID == old.ID {
		t.Fatalf("portable service did not rebind port %d", old.Port)
	}
	result, err := controlClient(next).Get(next.address() + "/api/v1/channels")
	if err != nil {
		t.Fatal(err)
	}
	defer result.Body.Close()
	var channels []struct{ UID, Alias string }
	if result.StatusCode != 200 || json.NewDecoder(result.Body).Decode(&channels) != nil ||
		len(channels) != 1 || channels[0].UID != "123" || channels[0].Alias != "Saved Channel" {
		t.Fatalf("saved channels were not loaded: %+v", channels)
	}
	if backup, err := os.ReadFile(filepath.Join(legacy, "config.json")); err != nil || string(backup) != saved {
		t.Fatalf("legacy config changed: %v", err)
	}
}
