package updater

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"echocast/internal/media"
)

const indexLimit = 1 << 20

var (
	releasePath = regexp.MustCompile(`^/Siilent-Sea/EchoCast/releases/download/v[0-9]+\.[0-9]+\.[0-9]+/[A-Za-z0-9_.-]+$`)
	cdnPath     = regexp.MustCompile(`^/github-production-release-asset(?:-2e65be)?/1480247468/[a-f0-9-]{36}$`)
	mirrorHost  = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$`)
	mirrorPath  = regexp.MustCompile(`^(/[A-Za-z0-9_.-]+)*$`)
)

type Transfer struct {
	Mirror    string
	Current   string // Keep looking when a mirror has no newer manifest.
	Expected  string // During installation require the version the user saw.
	Preferred string // Try the source that served the verified manifest first.
	Report    func(Progress)
}

type Progress struct {
	Phase  string `json:"phase"`
	Source string `json:"source,omitempty"`
	Bytes  int64  `json:"bytes"`
	Total  int64  `json:"total"`
}

func (t Transfer) report(p Progress) {
	if t.Report != nil {
		t.Report(p)
	}
}

type Service struct {
	key          ed25519.PublicKey
	transport    http.RoundTripper
	checkTimeout time.Duration
	stallTimeout time.Duration
	Dir          string
}

func New(dir string, key ed25519.PublicKey, t http.RoundTripper) *Service {
	if t == nil {
		transport := media.NewTransport()
		transport.ResponseHeaderTimeout = 8 * time.Second
		transport.MaxResponseHeaderBytes = 64 << 10
		t = transport
	}
	return &Service{key: key, transport: t, Dir: dir, checkTimeout: 6 * time.Second, stallTimeout: 12 * time.Second}
}

func (s *Service) CanVerify() bool { return len(s.key) == ed25519.PublicKeySize }

func (s *Service) Close() {
	if t, ok := s.transport.(interface{ CloseIdleConnections() }); ok {
		t.CloseIdleConnections()
	}
}

func secureURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && u.Fragment == "" && u.Opaque == "" &&
		u.RawPath == "" && !u.ForceQuery && (u.Port() == "" || u.Port() == "443") && len(u.String()) <= 8192
}

func assetURL(u *url.URL) bool {
	return secureURL(u) && u.Hostname() == "github.com" && u.RawQuery == "" && path.Clean(u.Path) == u.Path && releasePath.MatchString(u.Path)
}

// MirrorPrefix accepts a static HTTPS directory. Only the exact manifest and
// asset URLs constructed from it are permitted, and redirects are disabled.
func MirrorPrefix(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || !secureURL(u) || len(raw) > 512 || len(u.Hostname()) > 253 ||
		!mirrorHost.MatchString(u.Hostname()) || u.RawQuery != "" || strings.HasSuffix(raw, "#") {
		return "", ErrAddress
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if !mirrorPath.MatchString(u.Path) || u.Path != "" && path.Clean(u.Path) != u.Path {
		return "", ErrAddress
	}
	return u.String(), nil
}

type source struct {
	label   string
	address string
	proxy   string
	static  bool
}

func sources(official string, opts Transfer) []source {
	var list []source
	if prefix, err := MirrorPrefix(opts.Mirror); err == nil && prefix != "" {
		u, _ := url.Parse(prefix)
		list = append(list, source{label: u.Hostname(), address: prefix + "/" + strings.TrimPrefix(official, ReleasePage+"/"), static: true})
	}
	for _, proxy := range []string{"gh-proxy.org", "gh-proxy.com"} {
		list = append(list, source{label: proxy, address: "https://" + proxy + "/" + official, proxy: proxy})
	}
	list = append(list, source{label: "GitHub", address: official})
	if official == IndexURL {
		list = append(list, source{label: "GitHub Raw", address: RawIndexURL})
	}
	for i, item := range list {
		if item.label == opts.Preferred {
			copy(list[1:i+1], list[:i])
			list[0] = item
			break
		}
	}
	return list
}

func (src source) allowsRedirect(u *url.URL, via []*http.Request) bool {
	if src.static || len(via) > 5 || !secureURL(u) || src.address == RawIndexURL {
		return false
	}
	origin := src.address
	if src.proxy != "" {
		if u.Hostname() != src.proxy || !strings.HasPrefix(u.Path, "/https://") {
			return false
		}
		origin = strings.TrimPrefix(origin, "https://"+src.proxy+"/")
		nested, err := url.Parse(strings.TrimPrefix(u.Path, "/"))
		if err != nil || nested.RawQuery != "" || !secureURL(nested) {
			return false
		}
		nested.RawQuery = u.RawQuery
		u = nested
	}
	switch u.Hostname() {
	case "github.com":
		return assetURL(u) && (u.String() == origin || origin == IndexURL && path.Base(u.Path) == "version.json")
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return cdnPath.MatchString(u.Path)
	default:
		return false
	}
}

func (s *Service) read(ctx context.Context, src source) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, src.address, nil)
	if err != nil || !secureURL(r.URL) {
		return nil, ErrAddress
	}
	r.Header.Set("User-Agent", "EchoCast-Update")
	r.Header.Set("Accept-Encoding", "identity")
	client := &http.Client{Transport: s.transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if !src.allowsRedirect(r.URL, via) {
			return ErrAddress
		}
		for _, header := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Referer"} {
			r.Header.Del(header)
		}
		return nil
	}}
	res, err := client.Do(r)
	if err != nil {
		// net/http errors include redirect URLs, which may contain CDN tokens.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrAddress) || errors.Is(err, media.ErrPolicy) {
			return nil, ErrAddress
		}
		return nil, errors.New("update source unavailable")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("release HTTP %d", res.StatusCode)
	}
	if enc := res.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		res.Body.Close()
		return nil, ErrIntegrity
	}
	return res, nil
}

func (s *Service) Check(ctx context.Context, opts Transfer) (Envelope, Manifest, string, error) {
	if !s.CanVerify() {
		return Envelope{}, Manifest{}, "", ErrSignature
	}
	var saved Envelope
	var manifest Manifest
	var sourceLabel string
	for _, src := range sources(IndexURL, opts) {
		if ctx.Err() != nil {
			return Envelope{}, Manifest{}, "", ctx.Err()
		}
		opts.report(Progress{Phase: "checking", Source: src.label})
		raw, m, err := s.checkSource(ctx, src, opts)
		if err != nil {
			continue
		}
		if opts.Expected != "" && m.Version != opts.Expected {
			continue
		}
		if opts.Current == "" || m.Newer(opts.Current) {
			return raw, m, src.label, nil
		}
		if sourceLabel == "" || m.Newer(manifest.Version) {
			saved, manifest, sourceLabel = raw, m, src.label
		}
	}
	if ctx.Err() != nil {
		return Envelope{}, Manifest{}, "", ctx.Err()
	}
	if sourceLabel != "" {
		return saved, manifest, sourceLabel, nil
	}
	return Envelope{}, Manifest{}, "", ErrSignature
}

func (s *Service) checkSource(ctx context.Context, src source, opts Transfer) (Envelope, Manifest, error) {
	ctx, cancel := context.WithTimeout(ctx, s.checkTimeout)
	defer cancel()
	res, err := s.read(ctx, src)
	var raw Envelope
	if err != nil {
		return raw, Manifest{}, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, indexLimit+1))
	if err != nil {
		return raw, Manifest{}, err
	}
	if len(b) > indexLimit || json.Unmarshal(b, &raw) != nil {
		return raw, Manifest{}, ErrSignature
	}
	opts.report(Progress{Phase: "verifying_signature", Source: src.label})
	m, err := Verify(raw, s.key)
	return raw, m, err
}
