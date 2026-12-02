package updater

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"echocast/internal/media"
	"echocast/internal/store"
)

var PublicKey string // injected by release builds from the published trust root
const ReleasePage = "https://github.com/Siilent-Sea/EchoCast/releases"
const IndexURL = ReleasePage + "/latest/download/version.json"
const RawIndexURL = "https://raw.githubusercontent.com/Siilent-Sea/EchoCast/main/version.json"
const limit int64 = 256 << 20

var ErrSignature = errors.New("update signature invalid or trust root unavailable")
var ErrIntegrity = errors.New("update binary failed size or SHA-256 verification")
var ErrPlatform = errors.New("release does not contain an update for this platform")
var ErrAddress = errors.New("update source forbidden")
var ErrVersion = errors.New("update is not newer")

type Asset struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	URL    string `json:"url"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Schema    int      `json:"schema_version"`
	Version   string   `json:"version"`
	Published string   `json:"published_at"`
	Notes     []string `json:"notes"`
	Assets    []Asset  `json:"assets"`
}
type Envelope struct {
	Raw       json.RawMessage `json:"manifest"`
	Signature string          `json:"signature"`
}
type Ticket struct {
	Manifest Envelope `json:"signed_manifest"`
	Target   string   `json:"target"`
	Staged   string   `json:"staged"`
}

func Key() ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(PublicKey)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}
func Encode(m Manifest, key ed25519.PrivateKey) (Envelope, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{Raw: raw, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, raw))}, nil
}
func Verify(raw Envelope, key ed25519.PublicKey) (Manifest, error) {
	sig, err := base64.StdEncoding.DecodeString(raw.Signature)
	var canonical bytes.Buffer
	if err != nil || len(key) != ed25519.PublicKeySize || json.Compact(&canonical, raw.Raw) != nil || !ed25519.Verify(key, canonical.Bytes(), sig) {
		return Manifest{}, ErrSignature
	}
	var m Manifest
	d := json.NewDecoder(bytes.NewReader(raw.Raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF || m.Schema != 1 || len(m.Assets) == 0 || len(m.Assets) > 12 || len(m.Notes) > 30 {
		return Manifest{}, ErrSignature
	}
	if _, ok := Version(m.Version); !ok {
		return Manifest{}, ErrSignature
	}
	if _, err := time.Parse(time.RFC3339, m.Published); err != nil {
		return Manifest{}, ErrSignature
	}
	seen := map[string]bool{}
	for _, a := range m.Assets {
		digest, err := hex.DecodeString(a.SHA256)
		u, parseErr := url.Parse(a.URL)
		platform := a.OS + "/" + a.Arch
		if err != nil || len(digest) != 32 || a.Bytes <= 0 || a.Bytes > limit || parseErr != nil ||
			!assetURL(u) || seen[platform] || !strings.HasPrefix(u.Path, "/Siilent-Sea/EchoCast/releases/download/v"+strings.TrimPrefix(m.Version, "v")+"/") {
			return Manifest{}, ErrSignature
		}
		seen[platform] = true
	}
	return m, nil
}
func Version(raw string) ([3]int, bool) {
	var v [3]int
	raw, _, _ = strings.Cut(strings.TrimPrefix(raw, "v"), "+")
	raw, _, _ = strings.Cut(raw, "-")
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strconv.Itoa(n) != p {
			return v, false
		}
		v[i] = n
	}
	return v, true
}
func (m Manifest) Newer(current string) bool {
	a, aok := Version(m.Version)
	b, bok := Version(current)
	return aok && bok && slices.Compare(a[:], b[:]) > 0
}
func (m Manifest) Asset(goos, arch string) (Asset, error) {
	for _, a := range m.Assets {
		if a.OS == goos && a.Arch == arch {
			return a, nil
		}
	}
	return Asset{}, ErrPlatform
}
func secureURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && u.Fragment == "" && u.Opaque == "" && (u.Port() == "" || u.Port() == "443")
}
func assetURL(u *url.URL) bool {
	return secureURL(u) && u.Hostname() == "github.com" && strings.HasPrefix(u.Path, "/Siilent-Sea/EchoCast/releases/download/") && u.RawQuery == "" && u.RawPath == "" && path.Clean(u.Path) == u.Path
}
func redirectURL(u *url.URL) bool {
	if !secureURL(u) {
		return false
	}
	switch u.Hostname() {
	case "github.com":
		return assetURL(u) || u.Path == "/Siilent-Sea/EchoCast/releases/latest/download/version.json"
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return true
	case "raw.githubusercontent.com":
		return u.Path == "/Siilent-Sea/EchoCast/main/version.json"
	}
	return false
}

type Service struct {
	key  ed25519.PublicKey
	http *http.Client
	Dir  string
}

func New(dir string, key ed25519.PublicKey, t http.RoundTripper) *Service {
	if t == nil {
		t = media.NewTransport()
	}
	return &Service{key: key, Dir: dir, http: &http.Client{Transport: t, Timeout: 2 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !redirectURL(r.URL) {
			return ErrAddress
		}
		r.Header.Del("Cookie")
		r.Header.Del("Authorization")
		return nil
	}}}
}
func (s *Service) read(ctx context.Context, address string) (*http.Response, error) {
	u, err := url.Parse(address)
	if err != nil || !redirectURL(u) {
		return nil, ErrAddress
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "EchoCast-Update")
	r.Header.Set("Accept-Encoding", "identity")
	res, err := s.http.Do(r)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		return nil, fmt.Errorf("release HTTP %d", res.StatusCode)
	}
	if enc := res.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		res.Body.Close()
		return nil, ErrIntegrity
	}
	return res, nil
}
func (s *Service) Check(ctx context.Context) (Envelope, Manifest, error) {
	var raw Envelope
	if len(s.key) == 0 {
		return raw, Manifest{}, ErrSignature
	}
	for _, addr := range []string{IndexURL, RawIndexURL} {
		res, err := s.read(ctx, addr)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
		res.Body.Close()
		if err != nil || len(b) > 1<<20 || json.Unmarshal(b, &raw) != nil {
			continue
		}
		m, err := Verify(raw, s.key)
		if err == nil {
			return raw, m, nil
		}
	}
	return raw, Manifest{}, ErrSignature
}
func (s *Service) Stage(ctx context.Context, raw Envelope, current, target string) (string, error) {
	m, err := Verify(raw, s.key)
	if err != nil {
		return "", err
	}
	if !m.Newer(current) {
		return "", ErrVersion
	}
	asset, err := m.Asset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(s.Dir, 0700); err != nil {
		return "", err
	}
	lock, err := store.Lock(filepath.Join(s.Dir, ".update.lock"))
	if err != nil {
		return "", err
	}
	defer lock.Close()
	res, err := s.read(ctx, asset.URL)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != asset.Bytes {
		return "", ErrIntegrity
	}
	file, err := os.CreateTemp(s.Dir, "download-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		file.Close()
		if !ok {
			os.Remove(file.Name())
		}
	}()
	if err = copyVerified(file, res.Body, asset); err != nil {
		return "", err
	}
	if err = file.Close(); err != nil {
		return "", err
	}
	id := store.ID()
	ticket := Ticket{Manifest: raw, Target: target, Staged: file.Name()}
	if err = store.Atomic(filepath.Join(s.Dir, id+".json"), ticket); err != nil {
		return "", err
	}
	ok = true
	return id, nil
}
func copyVerified(out *os.File, in io.Reader, asset Asset) error {
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, digest), io.LimitReader(in, asset.Bytes+1))
	if err != nil {
		return err
	}
	if n != asset.Bytes || hex.EncodeToString(digest.Sum(nil)) != strings.ToLower(asset.SHA256) {
		return ErrIntegrity
	}
	return out.Sync()
}
func (s *Service) Ticket(id string) (Ticket, Manifest, Asset, error) {
	var ticket Ticket
	if len(id) != 64 || strings.ContainsAny(id, "/\\.") {
		return ticket, Manifest{}, Asset{}, ErrIntegrity
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
	if err != nil {
		return ticket, Manifest{}, Asset{}, err
	}
	if json.Unmarshal(b, &ticket) != nil || !filepath.IsAbs(ticket.Target) || filepath.Dir(ticket.Staged) != s.Dir || !strings.HasPrefix(filepath.Base(ticket.Staged), "download-") {
		return ticket, Manifest{}, Asset{}, ErrIntegrity
	}
	m, err := Verify(ticket.Manifest, s.key)
	if err != nil {
		return ticket, m, Asset{}, err
	}
	asset, err := m.Asset(runtime.GOOS, runtime.GOARCH)
	return ticket, m, asset, err
}
func (s *Service) Remove(id string) {
	ticket, _, _, err := s.Ticket(id)
	if err == nil {
		os.Remove(ticket.Staged)
		os.Remove(filepath.Join(s.Dir, id+".json"))
	}
}

// Swap verifies a second time into a same-directory executable, then keeps a
// rollback link until the restarted instance passes its readiness check.
func Swap(ticket Ticket, asset Asset, boot func() error) error {
	info, err := os.Lstat(ticket.Target)
	if err != nil || !info.Mode().IsRegular() {
		return ErrIntegrity
	}
	in, err := os.Open(ticket.Staged)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(ticket.Target)
	staged, err := os.CreateTemp(dir, ".echocast-next-")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	err = copyVerified(staged, in, asset)
	if err == nil {
		err = staged.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = staged.Sync()
	}
	if closeErr := staged.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	rollback := filepath.Join(dir, ".echocast-rollback-"+store.ID()[:16])
	if err = os.Link(ticket.Target, rollback); err != nil {
		return err
	}
	if err = os.Rename(staged.Name(), ticket.Target); err != nil {
		os.Remove(rollback)
		return err
	}
	if boot != nil {
		if err = boot(); err != nil {
			if restore := os.Rename(rollback, ticket.Target); restore != nil {
				return fmt.Errorf("rollback failed: %w", restore)
			}
			return err
		}
	}
	os.Remove(rollback)
	return nil
}
