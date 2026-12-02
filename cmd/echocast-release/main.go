// echocast-release signs update metadata and emits checksums for packaged assets.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"echocast/internal/updater"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) == 3 && os.Args[1] == "--checksums-only" {
		hashes, _, err := collectArtifacts(os.Args[2], "")
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(os.Args[2], "SHA256SUMS"), []byte(hashes), 0644)
	}
	if len(os.Args) != 4 {
		return fmt.Errorf("usage: echocast-release DIST VERSION NOTES_FILE or echocast-release --checksums-only DIST")
	}
	dir, version, notesPath := os.Args[1], strings.TrimPrefix(os.Args[2], "v"), os.Args[3]
	if _, ok := updater.Version(version); !ok {
		return fmt.Errorf("invalid release version")
	}
	raw, err := base64.StdEncoding.DecodeString(os.Getenv("ECHOCAST_RELEASE_SIGNING_KEY"))
	if err != nil {
		return updater.ErrSignature
	}
	if len(raw) == ed25519.SeedSize {
		raw = ed25519.NewKeyFromSeed(raw)
	}
	if len(raw) != ed25519.PrivateKeySize {
		return updater.ErrSignature
	}
	key := ed25519.PrivateKey(raw)
	if base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) != os.Getenv("ECHOCAST_RELEASE_PUBLIC_KEY") {
		return updater.ErrSignature
	}
	notes, err := os.ReadFile(notesPath)
	if err != nil {
		return err
	}
	m := updater.Manifest{Schema: 1, Version: version, Published: time.Now().UTC().Format(time.RFC3339), Notes: []string{}}
	for _, line := range strings.Split(string(notes), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "-"))
		if line != "" && len(m.Notes) < 30 {
			m.Notes = append(m.Notes, line)
		}
	}
	hashes, assets, err := collectArtifacts(dir, version)
	if err != nil {
		return err
	}
	m.Assets = assets
	if len(m.Assets) != 4 {
		return fmt.Errorf("expected four platform update assets")
	}
	data, err := updater.Encode(m, key)
	if err != nil {
		return err
	}
	if _, err = updater.Verify(data, key.Public().(ed25519.PublicKey)); err != nil {
		return err
	}
	bytes, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "version.json"), append(bytes, '\n'), 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(hashes), 0644)
}

func collectArtifacts(dir, version string) (string, []updater.Asset, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, err
	}
	var hashes strings.Builder
	var assets []updater.Asset
	for _, entry := range files {
		name := entry.Name()
		if entry.IsDir() || name == "version.json" || name == "SHA256SUMS" {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return "", nil, err
		}
		hash := sha256.New()
		length, err := io.Copy(hash, f)
		f.Close()
		if err != nil {
			return "", nil, err
		}
		sum := hex.EncodeToString(hash.Sum(nil))
		fmt.Fprintf(&hashes, "%s  %s\n", sum, name)
		if rawName, ok := strings.CutPrefix(name, "echocast-update-"); ok && version != "" {
			platform := strings.TrimSuffix(rawName, ".exe")
			osName, arch, ok := strings.Cut(platform, "-")
			if !ok {
				return "", nil, updater.ErrPlatform
			}
			assets = append(assets, updater.Asset{OS: osName, Arch: arch, URL: updater.ReleasePage + "/download/v" + version + "/" + name, Bytes: length, SHA256: sum})
		}
	}
	if hashes.Len() == 0 {
		return "", nil, fmt.Errorf("no release artifacts in %s", dir)
	}
	return hashes.String(), assets, nil
}
