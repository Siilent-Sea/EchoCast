package bili

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"echocast/internal/media"
	"echocast/internal/radio"
	"echocast/internal/store"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mockResponse(r *http.Request, status int, payload string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(payload)), Request: r}
}
func clientFixture(t *testing.T, trans testTransport) *Client {
	t.Helper()
	doc, err := store.Open(filepath.Join(t.TempDir(), "credentials.json"), store.Credentials{SchemaVersion: 1, Buvid3: "synthetic-fingerprint", Session: "synthetic-test-session"})
	if err != nil {
		t.Fatal(err)
	}
	return New(doc, trans)
}
func TestWBIRotationSingleflightAndRetry(t *testing.T) {
	var calls, nav atomic.Int32
	client := clientFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			i := nav.Add(1)
			key := strings.Repeat("abcdef0123456789", 2)
			if i > 1 {
				key = fmt.Sprintf("%032d", i)
			}
			return mockResponse(r, 200, fmt.Sprintf(`{"code":0,"data":{"wbi_img":{"img_url":"https://i.hdslb.com/%s.png","sub_url":"https://i.hdslb.com/%s.png"}}}`, key, strings.Repeat("0", 32))), nil
		case "/signed":
			if !strings.Contains(r.URL.RawQuery, "name=a%20bc") || strings.ContainsAny(r.URL.RawQuery, "+!'()*") || r.URL.Query().Get("w_rid") == "" {
				t.Errorf("invalid WBI query: %s", r.URL.RawQuery)
			}
			if calls.Add(1) == 1 {
				return mockResponse(r, 200, `{"code":-352}`), nil
			}
			return mockResponse(r, 200, `{"code":0,"data":{"ok":true}}`), nil
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			return mockResponse(r, 500, ""), nil
		}
	})
	now := time.Unix(1720000000, 0)
	client.now = func() time.Time { return now }
	a := client.Cred.Read()
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() {
			if _, err := client.key(context.Background(), a, ""); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if nav.Load() != 1 {
		t.Fatalf("concurrent key fetches %d", nav.Load())
	}
	if _, err := client.request(context.Background(), Main, "/signed", url.Values{"name": {"a !b'()*c"}}, nil, true, false, false, a); err != nil {
		t.Fatal(err)
	}
	if nav.Load() != 2 || calls.Load() != 2 {
		t.Fatalf("retry nav=%d signed=%d", nav.Load(), calls.Load())
	}
	now = now.Add(6*time.Hour - time.Second)
	if _, err := client.key(context.Background(), a, ""); err != nil {
		t.Fatal(err)
	}
	if nav.Load() != 2 {
		t.Fatal("key rotated early")
	}
	now = now.Add(time.Second)
	if _, err := client.key(context.Background(), a, ""); err != nil {
		t.Fatal(err)
	}
	if nav.Load() != 3 {
		t.Fatal("key did not rotate at six hours")
	}
}
func TestIndependentBreakersAndDegradedCache(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var anonymous atomic.Int32
	now := time.Unix(1720000000, 0)
	client := clientFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/late":
			close(started)
			<-release
			return mockResponse(r, 200, `{"code":0,"data":{}}`), nil
		case "/limit":
			res := mockResponse(r, 412, "")
			res.Header.Set("Retry-After", "150")
			return res, nil
		case "/live-limit":
			return mockResponse(r, 200, `{"code":-412}`), nil
		case "/play":
			if strings.Contains(r.Header.Get("Cookie"), "SESSDATA") {
				t.Error("anonymous playback leaked session")
			}
			anonymous.Add(1)
			return mockResponse(r, 200, fmt.Sprintf(`{"code":0,"data":{"url":"https://cdn.bilivideo.com/sample?deadline=%d"}}`, now.Add(30*time.Second).Unix())), nil
		default:
			return mockResponse(r, 200, `{"code":0,"data":{}}`), nil
		}
	})
	client.now = func() time.Time { return now }
	a := client.Cred.Read()
	done := make(chan error, 1)
	go func() {
		_, err := client.request(context.Background(), Main, "/late", nil, nil, false, false, false, a)
		done <- err
	}()
	<-started
	if _, err := client.request(context.Background(), Main, "/limit", nil, nil, false, false, false, a); !errors.Is(err, ErrCooldown) {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mainGen, left := client.MainBreaker.Snapshot(now)
	if mainGen != 1 || left != 150*time.Second {
		t.Fatalf("main generation/cooldown %d/%s", mainGen, left)
	}
	if _, left := client.LiveBreaker.Snapshot(now); left != 0 {
		t.Fatal("main limit changed live bucket")
	}
	if _, err := client.request(context.Background(), Live, "/live-limit", nil, nil, false, false, false, a); !errors.Is(err, ErrCooldown) {
		t.Fatal(err)
	}
	if _, left := client.LiveBreaker.Snapshot(now); left != 120*time.Second {
		t.Fatalf("live cooldown %s", left)
	}
	for range 2 {
		if _, degraded, err := client.rawPlay(context.Background(), Main, "/play", nil, a); err != nil || !degraded {
			t.Fatalf("fallback: %v %v", degraded, err)
		}
	}
	if anonymous.Load() != 1 {
		t.Fatalf("degraded cache missed, calls=%d", anonymous.Load())
	}
	now = now.Add(31 * time.Second)
	if _, _, err := client.rawPlay(context.Background(), Main, "/play", nil, a); err != nil || anonymous.Load() != 2 {
		t.Fatalf("signed URL expiry: calls=%d err=%v", anonymous.Load(), err)
	}
	if ttl := degradedTTL(now.Add(time.Minute), now, time.Second); ttl != 15*time.Second {
		t.Fatalf("short floor %s", ttl)
	}
}
func TestPlaybackPlanCodecsProgressiveAndWarm(t *testing.T) {
	var warms atomic.Int32
	calls := make(chan struct{}, 2)
	client := clientFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/x/player/playurl" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("fnval") == "1" {
			return mockResponse(r, 200, `{"code":0,"data":{"quality":64,"durl":[{"url":"https://cdn.bilivideo.com/sample.mp4"}]}}`), nil
		}
		return mockResponse(r, 200, `{
   "code":0,"data":{"quality":80,"dash":{"duration":45,
    "video":[
     {"id":64,"baseUrl":"https://cdn.bilivideo.com/v1","codecs":"avc1.64001f","codecid":7,"bandwidth":6000,"SegmentBase":{"Initialization":"0-10","indexRange":"11-19"}},
     {"id":80,"baseUrl":"https://cdn.bilivideo.com/v2","codecs":"avc1.640028","codecid":7,"bandwidth":9000,"SegmentBase":{"Initialization":"0-10","indexRange":"11-19"}},
     {"id":80,"baseUrl":"https://cdn.bilivideo.com/hevc","codecs":"hev1.0","codecid":12,"bandwidth":10000}],
    "audio":[{"id":30280,"baseUrl":"https://cdn.bilivideo.com/not-aac","codecs":"ec-3","bandwidth":999},
     {"id":30280,"baseUrl":"https://cdn.bilivideo.com/aac","codecs":"mp4a.40.2","bandwidth":400,"SegmentBase":{"Initialization":"0-40","indexRange":"41-59"}}]}}}`), nil
	})
	transport := testTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Range") != "bytes=0-1" {
			t.Errorf("edge warming headers %v", r.Header)
		}
		warms.Add(1)
		calls <- struct{}{}
		return mockResponse(r, 206, "01"), nil
	})
	broker := media.New(media.Client(transport), client.Generation)
	ctx := context.Background()
	part := radio.Part{UID: "1", BVID: "BVTEST123456", CID: "2", Duration: 45}
	plan, err := client.VOD(ctx, ctx, broker, part, 80, true)
	if err != nil || plan.Transport != "dash" || plan.Audio != "mp4a.40.2" || plan.Video != "avc1.640028" {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	manifest, err := broker.Resolve(filepath.Base(plan.Handle), media.MPD)
	if err != nil || strings.Count(manifest.Manifest, "<BaseURL>/api/v1/proxy/media/") != 3 || strings.Contains(manifest.Manifest, "https://") || strings.Contains(manifest.Manifest, "hev1") {
		t.Fatalf("manifest parsing failed: %v", err)
	}
	for range 2 {
		select {
		case <-calls:
		case <-time.After(time.Second):
			t.Fatal("edge warm did not run")
		}
	}
	if warms.Load() != 2 {
		t.Fatalf("edge warms %d", warms.Load())
	}
	plan, err = client.VOD(ctx, ctx, broker, part, 64, false)
	if err != nil || plan.Transport != "http" || plan.Container != "mp4" || plan.Quality != 64 {
		t.Fatalf("durl=%+v %v", plan, err)
	}
}
