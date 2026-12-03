package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"echocast/internal/bili"
	"echocast/internal/providers"
	"echocast/internal/store"
)

func TestDynamicsUsesWBISigningAndDecodesStringAndIntTimestamps(t *testing.T) {
	var sawDynamic bool
	upstream := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"code":0,"data":{}}`
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			body = `{"code":0,"data":{"b_3":"buvid3-fixture","b_4":"buvid4-fixture"}}`
		case "/x/web-interface/nav":
			body = `{"code":0,"data":{"wbi_img":{"img_url":"https://i.hdslb.com/` + strings.Repeat("a", 32) + `.png","sub_url":"https://i.hdslb.com/` + strings.Repeat("b", 32) + `.png"}}}`
		case "/x/polymer/web-dynamic/v1/feed/space":
			sawDynamic = true
			q := r.URL.Query()
			if q.Get("w_rid") == "" || q.Get("wts") == "" {
				t.Errorf("expected WBI signature on feed/space, got %s", r.URL.RawQuery)
			}
			if q.Get("host_mid") != "1789460279" || q.Get("platform") != "web" || q.Get("web_location") != "333.1387" || q.Get("features") == "" {
				t.Errorf("missing expected web dynamic params: %s", r.URL.RawQuery)
			}
			body = `{"code":0,"data":{"has_more":true,"offset":"cursor-2","items":[` +
				`{"id_str":"1001","modules":{"module_author":{"pub_ts":"1796013828"},"module_dynamic":{"desc":null,"major":{"opus":{"title":"Opus Title","jump_url":"//www.bilibili.com/opus/1001","summary":{"text":"Opus summary"},"pics":[{"url":"https://i0.hdslb.com/bfs/pic.jpg"}]}},"additional":null}}},` +
				`{"id_str":"1002","modules":{"module_author":{"pub_ts":1700000000},"module_dynamic":{"desc":{"text":"Int timestamp post"},"major":null,"additional":null}}}` +
				`]}}`
		}
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
	profile, err := store.OpenProfile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { profile.Close() })
	s, err := newServer(Config{DataDir: profile.Dir}, fstest.MapFS{}, upstream, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.settings.Edit(func(cfg *Settings) error {
		cfg.Channels = []bili.Channel{{UID: "1789460279", Alias: "Creator"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	res := runRequest(s, "GET", api+"/dynamics/1789460279", "localhost", "127.0.0.1:8000", nil, nil)
	if res.Code != 200 {
		t.Fatalf("expected 200, got %d %s", res.Code, res.Body.String())
	}
	if !sawDynamic {
		t.Fatal("upstream feed/space was not called")
	}
	var payload struct {
		Posts  []providers.Post `json:"posts"`
		More   bool             `json:"more"`
		Offset string           `json:"offset"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.More || payload.Offset != "cursor-2" || len(payload.Posts) != 2 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.Posts[0].Text != "Opus summary" || payload.Posts[0].Link != "https://www.bilibili.com/opus/1001" || payload.Posts[0].At == "" || len(payload.Posts[0].Images) != 1 {
		t.Fatalf("unexpected opus post: %+v", payload.Posts[0])
	}
	if payload.Posts[1].Text != "Int timestamp post" || payload.Posts[1].Link != "https://t.bilibili.com/1002" || payload.Posts[1].At != "2023-11-14T22:13:20Z" {
		t.Fatalf("unexpected int-ts post: %+v", payload.Posts[1])
	}
}
