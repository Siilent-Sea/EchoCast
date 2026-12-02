package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func parsed(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}
func response(req *http.Request, status int, h http.Header, body string, length int64) *http.Response {
	return &http.Response{Request: req, StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: length}
}
func TestDestinationAndRedirectPolicy(t *testing.T) {
	for _, address := range []string{"https://video.bilivideo.com.evil.invalid/", "https://evilbilivideo.com/", "http://video.bilivideo.com/", "https://user@bilivideo.com/", "https://127.0.0.1/"} {
		if err := Validate(parsed(address)); !errors.Is(err, ErrPolicy) {
			t.Errorf("allowed %s", address)
		}
	}
	if err := Validate(parsed("https://media.bilivideo.cn:8082/")); err != nil {
		t.Fatal(err)
	}
	if conn, err := DialContext(context.Background(), "tcp", "127.0.0.1:443"); !errors.Is(err, ErrPolicy) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("private dial: %v", err)
	}
	hops := 0
	b := New(Client(transport(func(req *http.Request) (*http.Response, error) {
		hops++
		return response(req, 302, http.Header{"Location": {"https://127.0.0.1/private"}}, "", 0), nil
	})), func() uint64 { return 0 })
	_, err := b.Fetch(context.Background(), Resource{URL: parsed("https://media.bilivideo.cn/"), Purpose: Media}, "GET", "", "")
	if !errors.Is(err, ErrPolicy) || hops != 1 {
		t.Fatalf("redirect: hops=%d error=%v", hops, err)
	}
}
func TestHLSAllURIs(t *testing.T) {
	b := New(nil, func() uint64 { return 2 })
	r := Resource{URL: parsed("https://media.bilivideo.com/a/master.m3u8?secret=upstream"), Purpose: HLS, Generation: 2}
	body := `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,URI="sound"
#EXT-X-STREAM-INF:BANDWIDTH=400000
variant
#EXT-X-MAP:URI="init.mp4"
#EXT-X-KEY:METHOD=AES-128,URI="/key"
#EXT-X-PART:DURATION=0.2,URI="part.m4s"
segment.m4s
`
	got, err := b.Rewrite(r, body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "/api/v1/proxy/hls/") != 2 || strings.Count(got, "/api/v1/proxy/media/") != 4 ||
		strings.Contains(got, "https://") || strings.Contains(got, "secret") || strings.Contains(got, "init.mp4") {
		t.Fatalf("rewrite: %s", got)
	}
	if _, err := b.Rewrite(r, "#EXTM3U\n#EXT-X-MAP:URI=\"https://127.0.0.1/private\""); !errors.Is(err, ErrPolicy) {
		t.Fatalf("unblocked map: %v", err)
	}
}
func TestRangeRepresentationAndRecovery(t *testing.T) {
	const raw = "0123456789"
	for _, tc := range []struct {
		name, method, rangeValue, ifRange string
		status                            int
		body, contentRange                string
		calls                             int
	}{
		{"full", "GET", "", "", 200, raw, "", 1},
		{"partial", "GET", "bytes=2-5", "", 206, "2345", "bytes 2-5/10", 1},
		{"suffix", "GET", "bytes=-3", "", 206, "789", "bytes 7-9/10", 1},
		{"open", "GET", "bytes=8-", "", 206, "89", "bytes 8-9/10", 1},
		{"unsatisfied", "GET", "bytes=11-", "", 416, "", "bytes */10", 1},
		{"head", "HEAD", "bytes=0-1", "", 206, "", "bytes 0-1/10", 1},
		{"validator", "GET", "bytes=2-3", "\"different\"", 200, raw, "", 1},
		{"recover", "GET", "bytes=2-7", "", 206, "234567", "bytes 2-7/10", 2},
		{"no-splice", "GET", "bytes=2-7", "", 206, "234", "bytes 2-7/10", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			b := New(Client(transport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Header.Get("Cookie") != "" || req.Header.Get("Accept-Encoding") != "identity" {
					t.Fatal("upstream credentials or nonidentity")
				}
				headers := http.Header{"Etag": {"\"same\""}, "Set-Cookie": {"private=synthetic"}, "Content-Type": {"video/x-flv"}}
				if req.Header.Get("Range") == "" || req.Header.Get("If-Range") == "\"different\"" {
					return response(req, 200, headers, raw, 10), nil
				}
				a, z, ok := requestedRange(req.Header.Get("Range"), 10)
				if !ok {
					headers.Set("Content-Range", "bytes */10")
					return response(req, 416, headers, "", 0), nil
				}
				headers.Set("Content-Range", fmt.Sprintf("bytes %d-%d/10", a, z))
				body := raw[a : z+1]
				if req.Method == "HEAD" {
					body = ""
				}
				if tc.calls == 2 {
					if calls == 1 {
						body = body[:3]
					} else {
						if req.Header.Get("Range") != "bytes=5-7" || req.Header.Get("If-Range") != "\"same\"" {
							t.Fatalf("retry headers: %v", req.Header)
						}
						if tc.name == "no-splice" {
							headers.Set("ETag", "\"changed\"")
						}
					}
				}
				return response(req, 206, headers, body, z-a+1), nil
			})), func() uint64 { return 1 })
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, "http://localhost/api/v1/proxy/media/token", nil)
			req.Header.Set("Cookie", "SESSDATA=synthetic")
			req.Header.Set("Range", tc.rangeValue)
			req.Header.Set("If-Range", tc.ifRange)
			err := b.Serve(rec, req, Resource{URL: parsed("https://media.bilivideo.com/a"), Purpose: Media, Generation: 1})
			if err != nil || rec.Code != tc.status || rec.Body.String() != tc.body || rec.Header().Get("Content-Range") != tc.contentRange ||
				calls != tc.calls || rec.Header().Get("Content-Type") != "video/x-flv" || rec.Header().Get("Set-Cookie") != "" {
				t.Fatalf("status=%d body=%q calls=%d headers=%v err=%v", rec.Code, rec.Body.String(), calls, rec.Header(), err)
			}
		})
	}
}
func tag(kind byte, ts uint32, payload []byte) []byte {
	out := make([]byte, 15+len(payload))
	out[0] = kind
	out[1], out[2], out[3] = byte(len(payload)>>16), byte(len(payload)>>8), byte(len(payload))
	setTimestamp(out, ts)
	copy(out[11:], payload)
	binary.BigEndian.PutUint32(out[len(out)-4:], uint32(11+len(payload)))
	return out
}
func flvHeader() []byte { return []byte{'F', 'L', 'V', 1, 5, 0, 0, 0, 11, 0, 0, 0, 0, 0, 0} }
func TestFLVSharedEpochExtendedAndSignedCTS(t *testing.T) {
	start := uint32(16_777_216 + 303)
	prefix := flvHeader()
	frames := [][]byte{
		tag(18, start, []byte{2}), tag(9, start, []byte{0x17, 0, 0, 0, 0}), tag(8, start, []byte{0xaf, 0, 0x12, 0x10}),
		tag(9, start, []byte{0x27, 1, 0xff, 0xff, 0xfb, 0x31}), tag(8, start+21, []byte{0xaf, 1, 0x12}), tag(9, start+40, []byte{0x27, 1, 0, 0, 0, 0}),
	}
	if Timestamp(frames[3]) != start || frames[3][7] == 0 {
		t.Fatal("fixture missing extended timestamp")
	}
	input := bytes.Join(append([][]byte{prefix}, frames...), nil)
	var n Normalizer
	var output [][]byte
	for i := 0; i < len(input); i += 7 {
		if err := n.Feed(input[i:min(i+7, len(input))], func(chunk []byte) error { output = append(output, bytes.Clone(chunk)); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.End(); err != nil {
		t.Fatal(err)
	}
	if len(output) != 7 || !bytes.Equal(output[0], prefix) {
		t.Fatalf("emitted %d chunks", len(output))
	}
	for i, want := range []uint32{0, 0, 0, 0, 21, 40} {
		if got := Timestamp(output[i+1]); got != want {
			t.Errorf("tag %d timestamp %d want %d", i, got, want)
		}
	}
	if !bytes.Equal(output[4][13:16], []byte{0xff, 0xff, 0xfb}) {
		t.Fatal("signed CTS changed")
	}
	oversized := []byte{9, 0x80, 0, 1, 0, 0, 0, 0, 0, 0, 0}
	var invalid *FormatError
	if err := n.Feed(oversized, func([]byte) error { return nil }); !errors.As(err, &invalid) {
		t.Fatalf("untyped oversize: %v", err)
	}
	if err := n.Feed(tag(8, 0, []byte{0xaf, 1}), func([]byte) error { t.Error("raw data emitted after failure"); return nil }); !errors.As(err, &invalid) {
		t.Fatalf("poisoned parser accepted: %v", err)
	}
}
func TestFLVDoesNotJumpOnWrapOrSharedDiscontinuity(t *testing.T) {
	n := new(Normalizer)
	var values []uint32
	emit := func(p []byte) error {
		if p[0] != 70 {
			values = append(values, Timestamp(p))
		}
		return nil
	}
	data := [][]byte{flvHeader(), tag(9, 0xfffffff0, []byte{0x17, 1}), tag(8, 0xfffffffa, []byte{0xaf, 1}),
		tag(9, 0x10, []byte{0x17, 1}), tag(8, 0x1a, []byte{0xaf, 1}), tag(9, 100000, []byte{0x17, 1}), tag(8, 100010, []byte{0xaf, 1})}
	for _, p := range data {
		if err := n.Feed(p, emit); err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(values) != "[0 10 32 42 42 52]" {
		t.Fatalf("timestamps %v", values)
	}
}

func TestFLVPreservesAudioStartingBeforeVideo(t *testing.T) {
	var n Normalizer
	var times []uint32
	emit := func(p []byte) error {
		if p[0] == 8 || p[0] == 9 {
			times = append(times, Timestamp(p))
		}
		return nil
	}
	for _, packet := range [][]byte{flvHeader(), tag(9, 20040, []byte{0x17, 1, 0, 0, 0}), tag(8, 20000, []byte{0xaf, 1}), tag(8, 20050, []byte{0xaf, 1})} {
		if err := n.Feed(packet, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.Finish(emit); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(times) != "[40 0 50]" {
		t.Fatalf("initial A/V offset: %v", times)
	}
}

func TestWeiboImageRefererAndCookieIsolation(t *testing.T) {
	b := New(nil, func() uint64 { return 5 })
	b.weibo = weiboClient(transport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "https://weibo.com/" {
			t.Fatalf("image headers leaked or lacked origin")
		}
		return response(r, 200, http.Header{"Content-Type": {"image/jpeg"}, "Set-Cookie": {"SUB=fixture"}}, "IMG", 3), nil
	}))
	resource := Resource{Purpose: WeiboImage, Generation: 5, URL: parsed("https://wx1.sinaimg.cn/synthetic.jpg")}
	handle, err := b.Mint(resource)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", handle, nil)
	req.Header.Set("Cookie", "SESSDATA=test; SUB=weibo")
	req.Header.Set("Authorization", "Bearer fixture")
	w := httptest.NewRecorder()
	if err := b.Serve(w, req, resource); err != nil || w.Code != 200 || w.Header().Get("Set-Cookie") != "" || w.Body.String() != "IMG" {
		t.Fatalf("proxy outcome %d %v", w.Code, err)
	}
	resource.URL = parsed("https://sinaimg.cn.example.invalid/image.jpg")
	if _, err := b.Mint(resource); !errors.Is(err, ErrPolicy) {
		t.Fatalf("image boundary %v", err)
	}
}

func TestVODEdgeMirrorRecoveryBeforeBody(t *testing.T) {
	var calls []string
	broker := New(Client(transport(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		if r.URL.Path == "/expired" {
			return response(r, 403, http.Header{}, "forbidden", 9), nil
		}
		return response(r, 206, http.Header{"Content-Range": {"bytes 0-1/4"}, "Content-Type": {"video/mp4"}}, "OK", 2), nil
	})), func() uint64 { return 0 })
	r := Resource{Purpose: Media, URL: parsed("https://video.bilivideo.com/expired"), Mirrors: []*url.URL{parsed("https://video.bilivideo.com/healthy")}}
	req := httptest.NewRequest("GET", "/api/v1/proxy/media/fixture", nil)
	req.Header.Set("Range", "bytes=0-1")
	w := httptest.NewRecorder()
	if err := broker.Serve(w, req, r); err != nil || w.Code != 206 || w.Body.String() != "OK" || len(calls) != 2 {
		t.Fatalf("mirror response status=%d requests=%v error=%v", w.Code, calls, err)
	}
	req.Header.Set("If-Range", "Wed, 21 Oct 2015 07:28:00 GMT")
	if err := broker.Serve(httptest.NewRecorder(), req, r); err == nil || len(calls) != 3 {
		t.Fatal("representation validator allowed switching to a different edge")
	}
	r.Mirrors = []*url.URL{parsed("https://127.0.0.1/")}
	if _, err := broker.Mint(r); !errors.Is(err, ErrPolicy) {
		t.Fatalf("untrusted fallback: %v", err)
	}
}
