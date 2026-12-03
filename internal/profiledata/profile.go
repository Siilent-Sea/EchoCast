package profiledata

import (
	"errors"
	"os"
	"path/filepath"
)

type Selection struct {
	Path        string `json:"path"`
	Mode        string `json:"mode"`
	Reason      string `json:"reason"`
	CanMigrate  bool   `json:"can_migrate"`
	Migration   string `json:"migration,omitempty"`
	destination string
}

type Hooks struct {
	Platform   string
	Home       string
	Getenv     func(string) string
	Executable func() (string, error)
	Lstat      func(string) (os.FileInfo, error)
	Writable   func(string) bool
}

func Resolve(explicit string, h Hooks) Selection {
	if explicit != "" {
		return Selection{Path: explicit, Mode: "explicit", Reason: "flag"}
	}
	if dir := h.Getenv("ECHOCAST_DATA_DIR"); dir != "" {
		return Selection{Path: dir, Mode: "explicit", Reason: "environment"}
	}
	switch h.Platform {
	case "windows":
		return windowsProfile(h)
	case "darwin":
		return Selection{Path: filepath.Join(h.Home, "Library", "Application Support", "EchoCast"), Mode: "system", Reason: "platform_default"}
	default:
		base := h.Getenv("XDG_DATA_HOME")
		if base == "" {
			base = filepath.Join(h.Home, ".local", "share")
		}
		return Selection{Path: filepath.Join(base, "echocast"), Mode: "system", Reason: "platform_default"}
	}
}

func windowsProfile(h Hooks) Selection {
	base := h.Getenv("LOCALAPPDATA")
	if base == "" {
		base = filepath.Join(h.Home, "AppData", "Local")
	}
	local := Selection{Path: filepath.Join(base, "EchoCast"), Mode: "local", Reason: "executable_unavailable"}
	exe, err := h.Executable()
	if err != nil {
		return local
	}
	parent := filepath.Dir(exe)
	data := filepath.Join(parent, "data")
	info, err := h.Lstat(data)
	if err == nil {
		if info.IsDir() && h.Writable(data) {
			return Selection{Path: data, Mode: "portable", Reason: "portable_existing"}
		}
		local.Reason = "portable_unusable"
		return local
	}
	if !errors.Is(err, os.ErrNotExist) {
		local.Reason = "portable_unusable"
		return local
	}
	writable := h.Writable(parent)
	for _, name := range []string{"config.json", "config.json.bak", "credentials.json", "credentials.json.bak", "store"} {
		// An unreadable legacy path is evidence to preserve it as well.
		if _, err := h.Lstat(filepath.Join(local.Path, name)); !errors.Is(err, os.ErrNotExist) {
			local.Reason = "legacy_preserved"
			if writable {
				local.CanMigrate, local.destination = true, data
			} else {
				local.Reason = "legacy_read_only"
			}
			return local
		}
	}
	if !writable {
		local.Reason = "executable_read_only"
		return local
	}
	return Selection{Path: data, Mode: "portable", Reason: "portable_new"}
}

func Writable(dir string) bool {
	f, err := os.CreateTemp(dir, ".echocast-write-test-")
	if err != nil {
		return false
	}
	closeErr := f.Close()
	removeErr := os.Remove(f.Name())
	return closeErr == nil && removeErr == nil
}

func (s Selection) MigrationTarget() (string, error) {
	if !s.CanMigrate || s.destination == "" || !Writable(filepath.Dir(s.destination)) {
		return "", errors.New("portable migration unavailable")
	}
	if _, err := os.Lstat(s.destination); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("portable destination is occupied")
	}
	return s.destination, nil
}
