package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ChooseFolder reports the local user's selection. Granting access is a separate action.
func ChooseFolder(ctx context.Context) (string, error) {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", `try
return POSIX path of (choose folder with prompt "EchoCast")
on error number -128
return ""
end try`)
	case "windows":
		command = exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-Command", `
$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false)
Add-Type -AssemblyName System.Windows.Forms
$owner=New-Object System.Windows.Forms.Form
$owner.TopMost=$true
$owner.StartPosition='CenterScreen'
$owner.Opacity=0
$owner.ShowInTaskbar=$false
$d=New-Object System.Windows.Forms.FolderBrowserDialog
try { if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::WriteLine($d.SelectedPath) } } finally { $d.Dispose(); $owner.Dispose() }`)
	case "linux":
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return "", ErrUnavailable
		}
		if path, err := exec.LookPath("zenity"); err == nil {
			command = exec.CommandContext(ctx, path, "--file-selection", "--directory", "--title=EchoCast")
		} else {
			command = exec.CommandContext(ctx, "kdialog", "--getexistingdirectory", ".", "--title", "EchoCast")
		}
	default:
		return "", ErrUnavailable
	}
	raw, err := command.Output()
	if err != nil {
		var failure *exec.ExitError
		if runtime.GOOS == "linux" && errors.As(err, &failure) && failure.ExitCode() == 1 && len(failure.Stderr) == 0 {
			return "", nil
		}
		return "", ErrUnavailable
	}
	path := strings.TrimSuffix(string(raw), "\n")
	if runtime.GOOS == "windows" {
		path = strings.TrimSuffix(path, "\r")
	}
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", ErrUnavailable
	}
	return filepath.Clean(path), nil
}
