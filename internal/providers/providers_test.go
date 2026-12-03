package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }
func reply(r *http.Request, status int, data string) (*http.Response, error) {
	return &http.Response{Request: r, StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data))}, nil
}
func TestLyricsSecondPassOnlyAfterZeroAndCache(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		status    int
		body      string
		wantCalls int
		wantFound bool
	}{
		{"zero", 200, "[]", 2, true}, {"5xx", 502, "{}", 1, false}, {"timeout", 0, "", 1, false}, {"invalid", 200, "null", 1, false},
		{"nonempty", 200, `[{"plainLyrics":"one"}]`, 1, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var calls atomic.Int32
			client := NewLyrics(t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
				first := calls.Add(1) == 1
				if r.URL.Query().Get("track_name") != "Echo" || first != (r.URL.Query().Get("artist_name") == "Artist") {
					t.Errorf("invalid lyrics query %s", r.URL.RawQuery)
				}
				if !first {
					return reply(r, 200, `[{"plainLyrics":"older"},{"syncedLyrics":"[00:00.01] hello"}]`)
				}
				if scenario.status == 0 {
					return nil, context.DeadlineExceeded
				}
				return reply(r, scenario.status, scenario.body)
			}))
			result, err := client.Search(context.Background(), "【Live】 Echo (2025.03.01)", "Artist")
			if scenario.wantFound && (err != nil || !result.Found) || !scenario.wantFound && err == nil {
				t.Fatalf("lyrics %+v err %v", result, err)
			}
			if scenario.wantFound {
				if scenario.name == "zero" && result.Synced == "" {
					t.Fatal("did not prioritize synced lyrics")
				}
				if _, err := client.Search(context.Background(), "Echo", "Artist"); err != nil {
					t.Fatal(err)
				}
			}
			if int(calls.Load()) != scenario.wantCalls {
				t.Fatalf("requests %d want %d", calls.Load(), scenario.wantCalls)
			}
		})
	}
}
func TestArchiveFivePageFilteringAndLocalTime(t *testing.T) {
	hits := 0
	archive := NewArchive(transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/actions":
			hits++
			if r.URL.Query().Get("uid") != "1" || r.URL.Query().Get("pn") != fmt.Sprint(hits) {
				t.Fatalf("query scope %s", r.URL.RawQuery)
			}
			rows := []string{}
			for i := range 50 {
				id := 2
				if i == 10 && hits == 5 {
					id = 3
				}
				rows = append(rows, fmt.Sprintf(`{"id":%d,"from_id":1,"liver_id":%d,"liver_name":"Fixture","action_name":"弹幕","extra":"note","created_at":{"seconds":"1760000000"}}`, hits*100+i, id))
			}
			return reply(r, 200, `{"total":5000,"items":[`+strings.Join(rows, ",")+"]}")
		case "/liver/space":
			return reply(r, 200, `{"live_list":[{"id":7,"title":"Example","start_at":"2026-01-02 09:15:00","end_at":"1801-01-01T00:00:00Z"}]}`)
		}
		return nil, errors.New("unexpected wire request")
	}))
	viewer, err := archive.Viewer(context.Background(), "1", "3", 1)
	if err != nil || viewer.ScannedPages != 5 || viewer.ScannedRows != 250 || len(viewer.Entries) != 1 || viewer.Entries[0].Streamer != "3" {
		t.Fatalf("viewer=%+v %v", viewer, err)
	}
	calendar, err := archive.Calendar(context.Background(), "3")
	if err != nil || len(calendar) != 1 || calendar[0].Start.Format(time.RFC3339) != "2026-01-02T09:15:00+08:00" || calendar[0].Duration != 0 {
		t.Fatalf("calendar %+v %v", calendar, err)
	}
	explicit, err := ParseStart("2026-01-02T01:15:00Z")
	if err != nil || !explicit.Equal(calendar[0].Start) {
		t.Fatalf("double zone shift %v %v", explicit, err)
	}
}
func TestArchiveExhaustedAndPartialPagination(t *testing.T) {
	short := NewArchive(transport(func(r *http.Request) (*http.Response, error) {
		return reply(r, 200, `{"total":0,"items":[{"id":1,"from_id":1,"liver_id":3,"liver_name":"F","action_name":"弹幕","extra":"hi","created_at":{"seconds":"1760000000"}}]}`)
	}))
	res, err := short.Viewer(context.Background(), "1", "3", 6)
	if err != nil || res.Complete || !res.Exhausted || res.ScannedPages != 1 {
		t.Fatalf("short page on page>1: res=%+v err=%v", res, err)
	}
	calls := 0
	partial := NewArchive(transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 3 {
			return nil, errors.New("upstream blip")
		}
		rows := make([]string, 50)
		for i := range rows {
			rows[i] = fmt.Sprintf(`{"id":%d,"from_id":1,"liver_id":3,"liver_name":"F","action_name":"弹幕","extra":"hi","created_at":{"seconds":"1760000000"}}`, calls*100+i)
		}
		return reply(r, 200, `{"total":500,"items":[`+strings.Join(rows, ",")+"]}")
	}))
	part, err := partial.Viewer(context.Background(), "1", "3", 1)
	if err != nil || !part.Partial || part.Exhausted || part.ScannedPages != 2 {
		t.Fatalf("partial scan: res=%+v err=%v", part, err)
	}
}
func TestWeiboJarsAndHTMLRejection(t *testing.T) {
	web := transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "weibo.com" || r.Header.Get("Cookie") != "SUB=web-fixture" {
			t.Fatal("wrong desktop jar")
		}
		return reply(r, 200, `{"ok":1,"data":{"list":[{"id":9,"text_raw":"actual post","user":{"id":3},"pic_ids":["photo"]}]}}`)
	})
	mobile := transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "m.weibo.cn" || r.Header.Get("Cookie") != "SUB=mobile-fixture" {
			t.Fatal("wrong mobile jar")
		}
		return reply(r, 200, `<!doctype html><title>Sign in</title>`)
	})
	weibo := NewWeibo(web, mobile)
	first, err := WeiboCookies("SUB=web-fixture; SESSDATA=unused")
	if err != nil || first != "SUB=web-fixture" {
		t.Fatalf("credential scope: %v", err)
	}
	feed, err := weibo.Fetch(context.Background(), "3", "weibo.com", first)
	if err != nil || feed.State != "logged" || len(feed.Posts) != 1 || len(feed.Posts[0].Images) != 1 {
		t.Fatalf("desktop post proof %v %v", feed, err)
	}
	if feed, err := weibo.Fetch(context.Background(), "3", "m.weibo.cn", "SUB=mobile-fixture"); err == nil || feed.State == "logged" {
		t.Fatal("200 login HTML was accepted")
	}
}
