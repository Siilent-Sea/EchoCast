package store

import (
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
)

// Output opens a granted directory for staging and publishing outputs.
func (g RootGrant) Output(dataDir, rel string, create bool) (*os.Root, error) {
	if !validRel(rel) || !containsPermission(g.Permissions, "create-output") {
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
	if create {
		if err := root.MkdirAll(rel, 0700); err != nil {
			return nil, err
		}
	}
	return root.OpenRoot(rel)
}
func containsPermission(perms []string, want string) bool {
	for _, perm := range perms {
		if perm == want {
			return true
		}
	}
	return false
}

// Publish reserves a collision-free visible name using a same-directory link.
// A surviving staging name is harmless and can be reconciled after restart.
func Publish(root *os.Root, staging, name string) (string, error) {
	if !validRel(staging) || !validRel(name) || path.Base(staging) != staging || path.Base(name) != name {
		return "", ErrRoot
	}
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 0; n < 10000; n++ {
		candidate := name
		if n > 0 {
			candidate = fmt.Sprintf("%s (%d)%s", base, n+1, ext)
		}
		if err := root.Link(staging, candidate); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		// Persist the visible name before dropping the staging name.
		if err := syncDir(root.Name()); err != nil {
			return candidate, err
		}
		if err := root.Remove(staging); err != nil {
			return candidate, err
		}
		return candidate, nil
	}
	return "", errors.New("output name capacity exceeded")
}
