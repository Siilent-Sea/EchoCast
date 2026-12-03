package desktop

import (
	"encoding/base64"
	"encoding/binary"
	"syscall"
	"unicode/utf16"

	packaging "echocast/packaging/windows"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

func helper(string) *exec.Cmd {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil
	}
	powershell := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	if info, err := os.Stat(powershell); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	script := utf16.Encode([]rune(packaging.TrayScript))
	payload := make([]byte, 2*len(script))
	for i, unit := range script {
		binary.LittleEndian.PutUint16(payload[2*i:], unit)
	}
	cmd := exec.Command(powershell, "-NoLogo", "-NoProfile", "-NonInteractive", "-STA",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(payload))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}
func desktopPath() string {
	for _, name := range []string{`Software\Microsoft\Windows\CurrentVersion\Explorer\Shell Folders`, `Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`} {
		key, err := registry.OpenKey(registry.CURRENT_USER, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		value, typ, err := key.GetStringValue("Desktop")
		key.Close()
		if err == nil {
			if typ == registry.EXPAND_SZ {
				if expanded, err := registry.ExpandString(value); err == nil {
					value = expanded
				}
			}
			if filepath.IsAbs(value) {
				return value
			}
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Desktop")
}
func shortcut(exe, profile, address, mode string) error {
	exe = filepath.Clean(exe)
	profile = filepath.Clean(profile)
	base := desktopPath()
	if mode == "direct" {
		return save(filepath.Join(base, "EchoCast.url"), []byte("[InternetShortcut]\r\nURL="+address+"\r\n"), 0600)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop'; $s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:ECHOCAST_LINK); $s.TargetPath=$env:ECHOCAST_EXE; $s.Arguments=$env:ECHOCAST_ARGS; $s.Save()`)
	cmd.Env = append(os.Environ(), "ECHOCAST_LINK="+filepath.Join(base, "EchoCast.lnk"), "ECHOCAST_EXE="+exe, "ECHOCAST_ARGS=--data-dir "+strconv.Quote(profile))
	return cmd.Run()
}
func register(exe, profile string) error {
	exe = filepath.Clean(exe)
	profile = filepath.Clean(profile)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\echocast`, registry.SET_VALUE|registry.CREATE_SUB_KEY)
	if err != nil {
		return err
	}
	defer key.Close()
	if err = key.SetStringValue("", "URL:EchoCast"); err != nil {
		return err
	}
	if err = key.SetStringValue("URL Protocol", ""); err != nil {
		return err
	}
	command, _, err := registry.CreateKey(key, `shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer command.Close()
	return command.SetStringValue("", "\""+exe+"\" --data-dir \""+profile+"\" --bookmark \"%1\"")
}
