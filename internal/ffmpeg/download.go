package ffmpeg

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha512"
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
	"strings"
	"time"

	"echocast/internal/media"
)

type Mirror string

const (
	NPMMirror Mirror = "npmmirror"
	NPMJS     Mirror = "npmjs"
)

var (
	ErrMirror      = errors.New("invalid mirror")
	ErrUnsupported = errors.New("unsupported platform")
	errDestination = errors.New("installer destination is not allowed")
	errIntegrity   = errors.New("installer archive integrity check failed")
	errArchive     = errors.New("invalid installer archive")
)

const (
	metadataLimit   = 128 << 10
	maxArchiveBytes = 100 << 20
	maxBinaryBytes  = 200 << 20
)

func (m Mirror) registry() string {
	switch m {
	case NPMMirror:
		return "registry.npmmirror.com"
	case NPMJS:
		return "registry.npmjs.org"
	default:
		return ""
	}
}

func (m Mirror) allowed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return m.registry() != "" && (host == m.registry() || m == NPMMirror && host == "cdn.npmmirror.com")
}

func mirrorClient(m Mirror, transport http.RoundTripper) *http.Client {
	if transport == nil {
		transport = media.NewTransport()
	}
	return &http.Client{
		Transport: transport, Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 5 || !m.allowed(req.URL) {
				return errDestination
			}
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
			return nil
		},
	}
}

func fetch(ctx context.Context, client *http.Client, m Mirror, address, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || !m.allowed(req.URL) {
		return nil, errDestination
	}
	req.Header.Set("User-Agent", "EchoCast Media Tools")
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("registry HTTP %d", response.StatusCode)
	}
	if encoding := response.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		response.Body.Close()
		return nil, errIntegrity
	}
	return response, nil
}

func resolvePackage(ctx context.Context, client *http.Client, mirror Mirror, pkg Package) (string, error) {
	escaped := strings.ReplaceAll(pkg.Name, "/", "%2f")
	address := "https://" + mirror.registry() + "/" + escaped + "/" + pkg.Version
	response, err := fetch(ctx, client, mirror, address, "application/json")
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	var meta struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Dist    struct {
			Tarball   string `json:"tarball"`
			Integrity string `json:"integrity"`
			SHA1      string `json:"shasum"`
		} `json:"dist"`
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, metadataLimit+1))
	if err != nil {
		return "", err
	}
	if len(body) > metadataLimit || json.Unmarshal(body, &meta) != nil || meta.Name != pkg.Name || meta.Version != pkg.Version {
		return "", errIntegrity
	}
	if meta.Dist.Integrity != pkg.Integrity || meta.Dist.SHA1 != pkg.SHA1 {
		return "", errIntegrity
	}
	u, err := url.Parse(meta.Dist.Tarball)
	if err != nil || !mirror.allowed(u) {
		return "", errDestination
	}
	return u.String(), nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(buf)
}

type transfer struct {
	size            int64
	integrity, sha1 string
}

type countedWriter struct {
	w       io.Writer
	onWrite func(int64)
}

func (w countedWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.onWrite(int64(n))
	if err != nil {
		err = errors.Join(errStorage, err)
	}
	return n, err
}

func download(ctx context.Context, client *http.Client, mirror Mirror, address string, pkg Package, dest *os.File, progress func(int64)) (transfer, error) {
	if pkg.ArchiveBytes <= 0 || pkg.ArchiveBytes > maxArchiveBytes {
		return transfer{}, errIntegrity
	}
	response, err := fetch(ctx, client, mirror, address, "application/octet-stream")
	if err != nil {
		return transfer{}, err
	}
	defer response.Body.Close()
	if response.ContentLength >= 0 && response.ContentLength != pkg.ArchiveBytes {
		return transfer{}, errIntegrity
	}
	a, b := sha512.New(), sha1.New()
	target := countedWriter{io.MultiWriter(dest, a, b), progress}
	n, err := io.Copy(target, io.LimitReader(contextReader{ctx, response.Body}, pkg.ArchiveBytes+1))
	if err != nil {
		return transfer{}, err
	}
	return transfer{n, "sha512-" + base64.StdEncoding.EncodeToString(a.Sum(nil)), hex.EncodeToString(b.Sum(nil))}, nil
}

func (t transfer) verified(pkg Package) bool {
	return t.size == pkg.ArchiveBytes && t.integrity == pkg.Integrity && t.sha1 == pkg.SHA1
}

func extractBinary(ctx context.Context, archive io.Reader, dest io.Writer, pkg Package) error {
	zipped, err := gzip.NewReader(contextReader{ctx, archive})
	if err != nil {
		return errArchive
	}
	defer zipped.Close()
	reader := tar.NewReader(zipped)
	seen := map[string]bool{}
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errArchive
		}
		name := header.Name
		if header.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}
		if !strings.HasPrefix(name, "package") || strings.ContainsAny(name, "\\:") || path.Clean(name) != name ||
			seen[name] || len(seen) >= 8 || len(header.PAXRecords) != 0 {
			return errArchive
		}
		seen[name] = true
		switch header.Typeflag {
		case tar.TypeDir:
			if header.Size != 0 || (name != "package" && name != "package/bin") {
				return errArchive
			}
		case tar.TypeReg, tar.TypeRegA:
			if name == pkg.Entry {
				if header.Size <= 0 || header.Size > maxBinaryBytes || header.Size != pkg.BinaryBytes {
					return errArchive
				}
				if n, err := io.Copy(dest, contextReader{ctx, reader}); err != nil || n != header.Size {
					if err != nil {
						return err
					}
					return errArchive
				}
			} else if !metadataEntry(name) || header.Size < 0 || header.Size > metadataLimit {
				return errArchive
			}
		default:
			return errArchive
		}
	}
	if !seen[pkg.Entry] {
		return errArchive
	}
	// Validate the gzip footer and allow only the tar's bounded zero padding.
	trailer, err := io.ReadAll(io.LimitReader(zipped, 32<<10))
	if err != nil || len(trailer) == 32<<10 {
		return errArchive
	}
	for _, v := range trailer {
		if v != 0 {
			return errArchive
		}
	}
	return ctx.Err()
}

func metadataEntry(name string) bool {
	switch name {
	case "package/package.json", "package/BUILDINFO.json", "package/LICENSE", "package/README.md":
		return true
	default:
		return false
	}
}
