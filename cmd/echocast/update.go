package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"echocast/internal/buildinfo"
	"echocast/internal/desktop"
	"echocast/internal/store"
	"echocast/internal/updater"
)

func restartArguments(profile string) []string {
	values := append([]string{}, os.Args[1:]...)
	return append(values, "--data-dir", profile, "--no-browser")
}
func launchUpdater(profile, id string) error {
	source, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	dir := filepath.Join(profile, "cache", "updates")
	path := filepath.Join(dir, "apply-"+id[:16])
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, f); err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	// Keep the helper independent from the profile's server context.
	args := []string{"--data-dir", profile, "--apply-verified-update", id, "--update-parent", strconv.Itoa(os.Getpid()), "--"}
	args = append(args, restartArguments(profile)...)
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		os.Remove(path)
		return err
	}
	go func() { cmd.Wait(); os.Remove(path) }()
	return nil
}
func readVersion(i instance, want string) bool {
	res, err := controlClient(i).Get(i.address() + "/api/v1/health")
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var health struct {
		Version string `json:"version"`
		ID      string `json:"instance_id"`
	}
	return res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&health) == nil && health.ID == i.ID &&
		strings.TrimPrefix(health.Version, "v") == strings.TrimPrefix(want, "v")
}
func applyUpdate(profile, id string, parent int, args []string) error {
	if path, err := os.Executable(); err == nil && strings.HasPrefix(filepath.Base(path), "apply-") {
		defer os.Remove(path)
	}
	if parent < 1 {
		return errors.New("missing update owner process")
	}
	dir, err := filepath.Abs(profile)
	if err != nil {
		return err
	}
	if canonical, err := filepath.EvalSymlinks(dir); err == nil {
		dir = canonical
	}
	location := filepath.Join(dir, "cache", "updates")
	service := updater.New(location, updater.Key(), nil)
	lock, err := store.Lock(filepath.Join(location, ".update.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	ticket, m, asset, err := service.Ticket(id)
	if err != nil {
		return err
	}
	if !m.Newer(buildinfo.Version) {
		return updater.ErrVersion
	}
	defer service.Remove(id)
	until := time.Now().Add(18 * time.Second)
	for processAlive(parent) && time.Now().Before(until) {
		time.Sleep(100 * time.Millisecond)
	}
	if processAlive(parent) {
		return errors.New("profile did not stop before update")
	}
	profileLock, err := store.Lock(filepath.Join(dir, ".lock"))
	if err != nil {
		return err
	}
	defer profileLock.Close()
	start := func() (func(), error) {
		cmd := exec.Command(ticket.Target, args...)
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		abort := func() {
			if done == nil {
				return
			}
			cmd.Process.Kill()
			<-done
		}
		deadline := time.Now().Add(14 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-done:
				return nil, errors.New("updated service exited before readiness")
			default:
			}
			i, err := readInstance(dir)
			if err == nil && i.PID == cmd.Process.Pid && readVersion(i, m.Version) {
				return abort, nil
			}
			time.Sleep(120 * time.Millisecond)
		}
		abort()
		return nil, errors.New("updated service failed readiness")
	}
	swapped := false
	err = updater.Swap(ticket, asset, func() error {
		swapped = true
		profileLock.Close()
		_, err := start()
		return err
	})
	if err != nil && swapped {
		cmd := exec.Command(ticket.Target, args...)
		if cmd.Start() == nil {
			cmd.Process.Release()
		}
	}
	if err == nil {
		var registered bool
		if b, readErr := os.ReadFile(filepath.Join(dir, "store", "desktop_protocol.json")); readErr == nil && json.Unmarshal(b, &registered) == nil && registered {
			desktop.Register(ticket.Target, dir)
		}
	}
	if log, openErr := openLog(dir); openErr == nil {
		if err != nil {
			io.WriteString(log, "update_failed\n")
		} else {
			io.WriteString(log, "update_applied\n")
		}
		log.Close()
	}
	return err
}
