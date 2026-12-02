package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var ErrRoot = errors.New("path unavailable or outside granted root")

type RootGrant struct {
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Permissions []string `json:"permissions"`
}

func overlaps(a, b string) bool {
	relative, err := filepath.Rel(a, b)
	return err == nil && filepath.IsLocal(relative)
}

// canonicalPath resolves existing ancestors even when the final path has yet
// to be created. A dangling symlink itself is never a missing component.
func canonicalPath(name string) (string, error) {
	absolute, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	ancestor := absolute
	for {
		resolved, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			suffix, err := filepath.Rel(ancestor, absolute)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, suffix), nil
		}
		parent := filepath.Dir(ancestor)
		if !errors.Is(err, os.ErrNotExist) || parent == ancestor {
			return "", err
		}
		if _, lstatErr := os.Lstat(ancestor); !errors.Is(lstatErr, os.ErrNotExist) {
			return "", err
		}
		ancestor = parent
	}
}

func (g RootGrant) canonical(dataDir string) (string, error) {
	if g.Path == "" || dataDir == "" {
		return "", ErrRoot
	}
	path, err := canonicalPath(g.Path)
	if err != nil {
		return "", ErrRoot
	}
	data, err := canonicalPath(dataDir)
	if err != nil || overlaps(path, data) || overlaps(data, path) {
		return "", ErrRoot
	}
	return path, nil
}
func (g RootGrant) Canonical(dataDir string) (RootGrant, error) {
	path, err := g.canonical(dataDir)
	if err != nil {
		return RootGrant{}, err
	}
	g.Path = path
	return g, g.Validate(dataDir)
}
func (g RootGrant) Validate(dataDir string) error {
	root, err := g.open(dataDir)
	if err != nil {
		return err
	}
	return root.Close()
}
func (g RootGrant) open(dataDir string) (*os.Root, error) {
	path, err := g.canonical(dataDir)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}
func validRel(rel string) bool {
	if !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\:") {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if strings.EqualFold(part, "credentials.json") {
			return false
		}
	}
	return true
}

func rootedTarget(root *os.Root, rel string) bool {
	target, err := canonicalPath(filepath.Join(root.Name(), filepath.FromSlash(rel)))
	if err != nil || !overlaps(root.Name(), target) {
		return false
	}
	relative, err := filepath.Rel(root.Name(), target)
	return err == nil && validRel(filepath.ToSlash(relative))
}

func (g RootGrant) Open(dataDir, rel, permission string) (*os.File, error) {
	if !validRel(rel) || !slices.Contains(g.Permissions, permission) {
		return nil, ErrRoot
	}
	root, err := g.open(dataDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if !rootedTarget(root, rel) {
		return nil, ErrRoot
	}
	// Reject symbolic links even when os.Root could safely follow them. This also
	// keeps aliases for excluded names out of the browser.
	parts := strings.Split(rel, "/")
	for i := range parts {
		info, err := root.Lstat(filepath.Join(parts[:i+1]...))
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, ErrRoot
		}
	}
	return root.Open(filepath.FromSlash(rel))
}
func Component(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune("/\\<>:\"|?*", r) {
			return '_'
		}
		return r
	}, value)
	for strings.Contains(value, "..") {
		value = strings.ReplaceAll(value, "..", "_")
	}
	value = strings.TrimRight(value, ". ")
	if value == "" {
		return "_"
	}
	base, _, _ := strings.Cut(strings.ToUpper(value), ".")
	if slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, base) ||
		len(base) == 4 && strings.ContainsRune("123456789", rune(base[3])) && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		value = "_" + value
	}
	return value
}

// ReadDirectory provides an os.Root-relative filesystem for bounded scanners.
func (g RootGrant) ReadDirectory(dataDir string) (*os.Root, error) {
	if !slices.Contains(g.Permissions, "list") || !slices.Contains(g.Permissions, "read-media") {
		return nil, ErrRoot
	}
	return g.open(dataDir)
}
