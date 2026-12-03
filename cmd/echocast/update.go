package main

import (
	"encoding/json"
	"errors"
	"flag"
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

func restartArguments(profile string, port int) []string {
	args := []string{"--data-dir", profile, "--port", strconv.Itoa(port), "--no-browser"}
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "data-dir", "port", "no-browser", "apply-verified-update", "update-parent":
		default:
			args = append(args, "--"+f.Name+"="+f.Value.String())
		}
	})
	return args
}

func launchUpdater(profile, id string, port int, resumeDefault bool) error {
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
	args = append(args, restartArguments(profile, port)...)
	cmd := exec.Command(path, args...)
	// Carry restart metadata without adding flags to the replacement binary.
	cmd.Env = append(os.Environ(), "ECHOCAST_UPDATE_RESTART=1",
		"ECHOCAST_RESUME_DEFAULT_PROFILE="+strconv.FormatBool(resumeDefault))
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
	start := func() error {
		cmd := exec.Command(ticket.Target, args...)
		if err := cmd.Start(); err != nil {
			return err
		}
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		deadline := time.Now().Add(14 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-done:
				return errors.New("updated service exited before readiness")
			default:
			}
			i, err := readInstance(dir)
			if err == nil && i.PID == cmd.Process.Pid && readVersion(i, m.Version) {
				return nil
			}
			time.Sleep(120 * time.Millisecond)
		}
		cmd.Process.Kill()
		<-done
		return errors.New("updated service failed readiness")
	}
	err = updater.Swap(ticket, asset, func() error {
		profileLock.Close()
		return start()
	})
	if err != nil {
		profileLock.Close()
		cmd := exec.Command(ticket.Target, args...)
		if cmd.Start() == nil {
			cmd.Process.Release()
		}
	}
	if err == nil {
		registerProfile(ticket.Target, dir)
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

func registerProfile(exe, dir string) {
	var registered bool
	cleanDir := filepath.Clean(dir)
	cleanExe := filepath.Clean(exe)
	if b, err := os.ReadFile(filepath.Join(cleanDir, "store", "desktop_protocol.json")); err == nil &&
		json.Unmarshal(b, &registered) == nil && registered {
		desktop.Register(cleanExe, cleanDir)
	}
}
