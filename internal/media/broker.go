package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"echocast/internal/store"
)

type Purpose string

const (
	Media      Purpose = "media"
	Image      Purpose = "image"
	WeiboImage Purpose = "weibo-image"
	HLS        Purpose = "hls"
	MPD        Purpose = "mpd"
	FLV        Purpose = "ws/live"
)

var ErrHandle = errors.New("media handle expired or unknown")

type Resource struct {
	URL            *url.URL
	Mirrors        []*url.URL
	Purpose        Purpose
	Referer        string
	Generation     uint64
	Representation string
	Expires        time.Time
	MIME           string
	Manifest       string
	Local          func() (*os.File, error)
}
type Broker struct {
	mu         sync.Mutex
	items      map[string]Resource
	keys       map[[32]byte]string
	active     map[uint64]map[*context.CancelFunc]bool
	warm       chan struct{}
	closed     bool
	client     *http.Client
	weibo      *http.Client
	generation func() uint64
}

func New(client *http.Client, generation func() uint64) *Broker {
	if client == nil {
		client = Client(nil)
	}
	return &Broker{items: map[string]Resource{}, keys: map[[32]byte]string{}, active: map[uint64]map[*context.CancelFunc]bool{}, warm: make(chan struct{}, 4), client: client, weibo: weiboClient(nil), generation: generation}
}
func (b *Broker) Mint(r Resource) (string, error) {
	if r.Local == nil && r.Purpose != MPD {
		if err := validatePurpose(r.URL, r.Purpose); err != nil {
			return "", err
		}
		for _, alt := range r.Mirrors {
			if err := validatePurpose(alt, r.Purpose); err != nil {
				return "", err
			}
		}
	}
	now := time.Now()
	if limit := now.Add(90 * time.Minute); r.Expires.IsZero() || r.Expires.After(limit) {
		r.Expires = limit
	}
	if !now.Before(r.Expires) || r.Generation != b.generation() {
		return "", ErrHandle
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || r.Generation != b.generation() {
		return "", ErrHandle
	}
	var signature [32]byte
	if r.URL != nil {
		material := fmt.Appendf(nil, "%d:%s:%s:%s:%s:%s", r.Generation, r.Purpose, r.Referer, r.Representation, r.MIME, r.URL.String())
		for _, mirror := range r.Mirrors {
			material = append(material, 0)
			material = append(material, mirror.String()...)
		}
		signature = sha256.Sum256(material)
		if previous := b.keys[signature]; previous != "" && now.Before(b.items[previous].Expires) {
			return "/api/v1/proxy/" + string(r.Purpose) + "/" + previous, nil
		}
		if r.Representation == "" {
			r.Representation = hex.EncodeToString(signature[:])
		}
	}
	if len(b.items) >= 16384 {
		for id, old := range b.items {
			if old.Generation != r.Generation || !now.Before(old.Expires) {
				delete(b.items, id)
			}
		}
		for key, id := range b.keys {
			if _, ok := b.items[id]; !ok {
				delete(b.keys, key)
			}
		}
	}
	if len(b.items) >= 65536 {
		return "", errors.New("media handle capacity exceeded")
	}
	key := store.ID()
	b.items[key] = r
	if r.URL != nil {
		b.keys[signature] = key
	}
	return "/api/v1/proxy/" + string(r.Purpose) + "/" + key, nil
}

func (b *Broker) Bind(parent context.Context, generation uint64) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	b.mu.Lock()
	if b.closed || generation != b.generation() {
		b.mu.Unlock()
		cancel()
		return ctx, cancel
	}
	if b.active[generation] == nil {
		b.active[generation] = map[*context.CancelFunc]bool{}
	}
	b.active[generation][&cancel] = true
	b.mu.Unlock()
	return ctx, func() {
		b.mu.Lock()
		delete(b.active[generation], &cancel)
		if len(b.active[generation]) == 0 {
			delete(b.active, generation)
		}
		b.mu.Unlock()
		cancel()
	}
}
func (b *Broker) Revoke() {
	b.mu.Lock()
	defer b.mu.Unlock()
	current := b.generation()
	for id, item := range b.items {
		if item.Generation != current {
			delete(b.items, id)
		}
	}
	for key, id := range b.keys {
		if _, ok := b.items[id]; !ok {
			delete(b.keys, key)
		}
	}
	for generation, active := range b.active {
		if generation == current {
			continue
		}
		for cancel := range active {
			(*cancel)()
		}
		delete(b.active, generation)
	}
}
func (b *Broker) Close() {
	b.mu.Lock()
	b.closed = true
	for _, active := range b.active {
		for cancel := range active {
			(*cancel)()
		}
	}
	clear(b.active)
	clear(b.items)
	clear(b.keys)
	b.mu.Unlock()
	b.client.CloseIdleConnections()
	b.weibo.CloseIdleConnections()
}

func (b *Broker) Resolve(key string, p Purpose) (Resource, error) {
	b.mu.Lock()
	r, ok := b.items[key]
	b.mu.Unlock()
	if !ok || r.Purpose != p || r.Generation != b.generation() || !time.Now().Before(r.Expires) {
		return Resource{}, ErrHandle
	}
	return r, nil
}
func (b *Broker) Fetch(ctx context.Context, r Resource, method, byteRange, ifRange string) (*http.Response, error) {
	if err := validatePurpose(r.URL, r.Purpose); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, r.URL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", r.Referer)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Encoding", "identity")
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	if ifRange != "" {
		req.Header.Set("If-Range", ifRange)
	}
	if r.Purpose == WeiboImage {
		req.Header.Set("Referer", "https://weibo.com/")
		return b.weibo.Do(req)
	}
	response, err := b.client.Do(req)
	// Retry other provider-declared edges only before sending any response
	// bytes. Mid-stream retries still require the existing representation proof.
	if r.Purpose == Media && ifRange == "" {
		for _, alternate := range r.Mirrors {
			if ctx.Err() != nil || err == nil && response.StatusCode != 401 && response.StatusCode != 403 && response.StatusCode != 404 && response.StatusCode != 410 {
				break
			}
			if response != nil {
				response.Body.Close()
			}
			next := r
			next.URL, next.Mirrors = alternate, nil
			response, err = b.Fetch(ctx, next, method, byteRange, ifRange)
		}
	}
	return response, err
}
func (b *Broker) Warm(ctx context.Context, r Resource) {
	select {
	case b.warm <- struct{}{}:
	default:
		return
	}
	defer func() { <-b.warm }()
	ctx, unbind := b.Bind(ctx, r.Generation)
	defer unbind()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	res, err := b.Fetch(ctx, r, http.MethodGet, "bytes=0-1", "")
	if err == nil {
		io.Copy(io.Discard, io.LimitReader(res.Body, 2))
		res.Body.Close()
	}
}
func (b *Broker) Serve(w http.ResponseWriter, req *http.Request, r Resource) error {
	switch r.Purpose {
	case MPD:
		w.Header().Set("Content-Type", "application/dash+xml")
		w.Header().Set("Cache-Control", "no-store")
		if req.Method != "HEAD" {
			io.WriteString(w, r.Manifest)
		}
		return nil
	case HLS:
		ctx, cancel := context.WithTimeout(req.Context(), 12*time.Second)
		defer cancel()
		res, err := b.Fetch(ctx, r, "GET", "", "")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("upstream playlist HTTP %d", res.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20+1))
		if err != nil || len(data) > 2<<20 {
			return errors.New("playlist exceeds limit or is incomplete")
		}
		if res.Request != nil {
			r.URL = res.Request.URL
		}
		out, err := b.Rewrite(r, string(data))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		if req.Method != "HEAD" {
			io.WriteString(w, out)
		}
		return nil
	}
	if r.Local != nil {
		f, err := r.Local()
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", r.MIME)
		if r.Representation != "" {
			w.Header().Set("ETag", fmt.Sprintf("%q", r.Representation))
		}
		w.Header().Set("Cache-Control", "private, no-store")
		http.ServeContent(w, req, info.Name(), info.ModTime(), f)
		return nil
	}
	return b.relay(w, req, r)
}

var uriAttribute = regexp.MustCompile(`(?:^|[:,])(?:[A-Z0-9-]*-)?URI="([^"]+)"`)

func (b *Broker) Rewrite(r Resource, body string) (string, error) {
	if !strings.HasPrefix(strings.TrimSpace(body), "#EXTM3U") {
		return "", errors.New("invalid HLS manifest")
	}
	var output strings.Builder
	variant := false
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			target, err := b.child(r, line, variant)
			if err != nil {
				return "", err
			}
			line = target
			variant = false
		} else if strings.HasPrefix(line, "#EXT") {
			if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
				variant = true
			}
			playlist := strings.HasPrefix(line, "#EXT-X-MEDIA:") || strings.HasPrefix(line, "#EXT-X-I-FRAME-STREAM-INF:") || strings.HasPrefix(line, "#EXT-X-RENDITION-REPORT:")
			matches := uriAttribute.FindAllStringSubmatchIndex(line, -1)
			for i := len(matches) - 1; i >= 0; i-- {
				start, end := matches[i][2], matches[i][3]
				target, err := b.child(r, line[start:end], playlist)
				if err != nil {
					return "", err
				}
				line = line[:start] + target + line[end:]
			}
		}
		output.WriteString(line)
		output.WriteByte('\n')
	}
	return output.String(), nil
}
func (b *Broker) child(r Resource, href string, playlist bool) (string, error) {
	u, err := r.URL.Parse(href)
	if err != nil {
		return "", ErrPolicy
	}
	if err = Validate(u); err != nil {
		return "", err
	}
	r.URL = u
	r.Mirrors = nil
	r.Representation = ""
	r.MIME = mime.TypeByExtension(strings.ToLower(path.Ext(u.Path)))
	r.Purpose = Media
	if playlist || strings.EqualFold(path.Ext(u.Path), ".m3u8") {
		r.Purpose = HLS
	}
	return b.Mint(r)
}
