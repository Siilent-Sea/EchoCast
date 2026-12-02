package desktop

import (
	"bytes"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func appPath(exe string) string {
	root := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if !strings.HasSuffix(root, ".app") {
		return ""
	}
	return root
}
func helper(exe string) *exec.Cmd {
	app := appPath(exe)
	if app == "" {
		return nil
	}
	path := filepath.Join(app, "Contents", "Helpers", "EchoCastTray")
	if st, err := os.Stat(path); err != nil || st.Mode().Perm()&0111 == 0 {
		return nil
	}
	return exec.Command(path)
}
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func shortcut(exe, profile, address, mode string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if mode == "launch" {
		body := "#!/bin/sh\nexec " + shellQuote(exe) + " --data-dir " + shellQuote(profile) + "\n"
		return save(filepath.Join(home, "Desktop", "EchoCast.command"), []byte(body), 0700)
	}
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(address))
	payload := "<?xml version=\"1.0\"?><plist version=\"1.0\"><dict><key>URL</key><string>" + b.String() + "</string></dict></plist>\n"
	return save(filepath.Join(home, "Desktop", "EchoCast.webloc"), []byte(payload), 0600)
}
func register(exe, _ string) error {
	app := appPath(exe)
	if app == "" {
		return ErrUnavailable
	}
	return exec.Command("/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister", "-f", app).Run()
}
