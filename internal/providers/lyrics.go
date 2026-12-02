package providers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"echocast/internal/media"
	"echocast/internal/store"
	"golang.org/x/sync/singleflight"
)

var ErrUnavailable = errors.New("provider unavailable")

func HTTP(deadline time.Duration, transport http.RoundTripper, direct bool) *http.Client {
	if transport == nil {
		t := media.NewTransport()
		if direct {
			t.DialContext = media.DialContext
		}
		transport = t
	}
	return &http.Client{Transport: transport, Timeout: deadline, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func get(ctx context.Context, client *http.Client, address string, header http.Header, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "EchoCast/0.2")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	for k, values := range header {
		req.Header[k] = values
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, ErrUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, ErrUnavailable
	}
	return b, nil
}

type Lyric struct {
	Track    string  `json:"trackName"`
	Artist   string  `json:"artistName"`
	Duration float64 `json:"duration"`
	Synced   string  `json:"syncedLyrics"`
	Plain    string  `json:"plainLyrics"`
	Found    bool    `json:"found"`
}
type lyricCache struct {
	Until time.Time
	Value Lyric
}
type Lyrics struct {
	client *http.Client
	dir    string
	flight singleflight.Group
}

func NewLyrics(dir string, transport http.RoundTripper) *Lyrics {
	return &Lyrics{client: HTTP(6*time.Second, transport, true), dir: dir}
}

var dateSuffix = regexp.MustCompile(`\s*[(（]\d{4}\.\d{2}\.\d{2}[)）]\s*$`)
var bracketPrefix = regexp.MustCompile(`^(?:\s*[【\[《][^】\]》]{1,24}[】\]》]\s*)+`)

func cleanSong(v string) string {
	val := strings.TrimSpace(dateSuffix.ReplaceAllString(strings.TrimSpace(v), ""))
	trimmed := strings.TrimSpace(bracketPrefix.ReplaceAllString(val, ""))
	if trimmed == "" {
		trimmed = val
	}
	return strings.TrimSpace(strings.Trim(trimmed, "「」『』《》【】[]()（）"))
}
func (l *Lyrics) Search(ctx context.Context, track, artist string) (Lyric, error) {
	track, artist = cleanSong(track), cleanSong(artist)
	if track == "" || len(track) > 512 || len(artist) > 512 {
		return Lyric{}, ErrUnavailable
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(track)+"\x00"+strings.ToLower(artist))))
	file := filepath.Join(l.dir, key+".json")
	ch := l.flight.DoChan(key, func() (any, error) {
		var old lyricCache
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &old) == nil && time.Now().Before(old.Until) {
			return old.Value, nil
		}
		// Both passes share a single request budget.
		ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		pass := func(artist string) ([]Lyric, error) {
			q := url.Values{"track_name": {track}}
			if artist != "" {
				q.Set("artist_name", artist)
			}
			data, err := get(ctx, l.client, "https://lrclib.net/api/search?"+q.Encode(), nil, 1<<20)
			if err != nil {
				return nil, err
			}
			var lyrics []Lyric
			if json.Unmarshal(data, &lyrics) != nil || lyrics == nil {
				return nil, ErrUnavailable
			}
			return lyrics, nil
		}
		candidates, err := pass(artist)
		if err != nil {
			return nil, err
		}
		if len(candidates) == 0 && artist != "" {
			candidates, err = pass("")
			if err != nil {
				return nil, err
			}
		}
		var value Lyric
		ttl := time.Hour
		for _, candidate := range candidates {
			if candidate.Synced != "" || candidate.Plain != "" {
				if !value.Found || value.Synced == "" && candidate.Synced != "" {
					value = candidate
					value.Found = true
				}
			}
		}
		if value.Found {
			ttl = 24 * time.Hour
		}
		store.Atomic(file, lyricCache{time.Now().Add(ttl), value})
		return value, nil
	})
	select {
	case <-ctx.Done():
		return Lyric{}, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return Lyric{}, result.Err
		}
		return result.Val.(Lyric), nil
	}
}
