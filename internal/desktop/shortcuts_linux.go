package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func desktopQuote(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`", "%", "%%").Replace(s) + "\""
}
func shortcut(exe, profile, address, mode string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Desktop")
	if found, err := exec.Command("xdg-user-dir", "DESKTOP").Output(); err == nil && filepath.IsAbs(strings.TrimSpace(string(found))) {
		dir = strings.TrimSpace(string(found))
	}
	body := "[Desktop Entry]\nName=EchoCast\nType=Application\nExec=" + desktopQuote(exe) + " --data-dir " + desktopQuote(profile) + "\nTerminal=false\n"
	if mode == "direct" {
		body = "[Desktop Entry]\nName=EchoCast\nType=Link\nURL=" + address + "\n"
	}
	return save(filepath.Join(dir, "EchoCast.desktop"), []byte(body), 0700)
}
func register(exe, profile string) error {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		data = filepath.Join(home, ".local", "share")
	}
	body := "[Desktop Entry]\nType=Application\nName=EchoCast\nNoDisplay=true\nExec=" + desktopQuote(exe) + " --data-dir " + desktopQuote(profile) + " --bookmark %u\nMimeType=x-scheme-handler/echocast;\n"
	if err := save(filepath.Join(data, "applications", "echocast-url.desktop"), []byte(body), 0600); err != nil {
		return err
	}
	return exec.Command("xdg-mime", "default", "echocast-url.desktop", "x-scheme-handler/echocast").Run()
}
