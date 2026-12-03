package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"echocast/internal/bili"
	"echocast/internal/radio"
	"echocast/internal/segments"
	"echocast/internal/store"
	"echocast/internal/updater"
)

func TestSignedReleaseNotesIncludeOnlySkippedStableVersions(t *testing.T) {
	signed := updater.Manifest{Version: "1.4.0", Notes: []string{"Signed", "Latest"}}
	history := []release{
		{Tag: "v1.1.0", Notes: "first update"},
		{Tag: "v1.4.0", Notes: "different latest notes"},
		{Tag: "v2.0.0", Notes: " unsigned upgrade "},
		{Tag: "v1.0.0", Notes: "baseline"},
		{Tag: "v0.9.0", Notes: "older"},
		{Tag: "v1.2.0-beta.1", Prerelease: true},
		{Tag: "v1.3.0", Draft: true},
		{Tag: "v1.2.0", Notes: "second update"},
		{Tag: "1.2.0", Notes: "duplicate"},
	}
	got := releaseNotes("1.0.0", history, &signed)
	versions := make([]string, 0, len(got))
	for _, item := range got {
		versions = append(versions, item.Version)
	}
	if !reflect.DeepEqual(versions, []string{"1.4.0", "v1.2.0", "v1.1.0"}) || got[0].Notes != "Signed\nLatest" || got[1].Notes != "second update" {
		t.Fatalf("unexpected notes: %+v", got)
	}
	if got := releaseNotes("1.4.0", history, &signed); len(got) != 0 {
		t.Fatalf("verified update at current version: %v", got)
	}
}

func TestUnsegmentedEpisodeAndLatestReplay(t *testing.T) {
	s := localFixture(t, Config{}, nil)
	const uid = "7003"
	if _, err := s.settings.Edit(func(cfg *Settings) error {
		cfg.Channels = append(cfg.Channels, bili.Channel{UID: uid, Alias: "Fixture"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	const old = "BVTEST123456"
	const newest = "BVTEST123457"
	if err := store.Atomic(s.catalogPath(uid), catalog{Parts: []radio.Part{
		{UID: uid, BVID: newest, CID: "8", Title: "Newest", Published: 150},
		{UID: uid, BVID: old, CID: "4", Title: "Older", Published: 90},
	}}); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *http.Response {
		w := runRequest(s, http.MethodGet, api+path, "localhost", "127.0.0.1:8000", nil, nil)
		return w.Result()
	}
	ref := segments.MediaRef{Kind: "bilibili", UID: uid, BVID: old, CID: "4"}
	path := func(ref segments.MediaRef) string {
		b, err := json.Marshal(ref)
		if err != nil {
			t.Fatal(err)
		}
		return "/segments/latest?" + url.Values{"media_ref": {string(b)}}.Encode()
	}
	res := get(path(ref))
	defer res.Body.Close()
	var empty struct {
		Found bool
		Run   json.RawMessage
	}
	if err := json.NewDecoder(res.Body).Decode(&empty); err != nil || res.StatusCode != 200 || empty.Found || string(empty.Run) != "null" {
		t.Fatalf("empty analysis status=%d payload=%+v err=%v", res.StatusCode, empty, err)
	}
	ref.CID = "32"
	unknown := get(path(ref))
	unknown.Body.Close()
	if unknown.StatusCode != 404 {
		t.Fatalf("unknown episode status %d", unknown.StatusCode)
	}
	replay := get("/channels/" + uid + "/latest-replay")
	defer replay.Body.Close()
	var body struct{ Replay replayUpload }
	if err := json.NewDecoder(replay.Body).Decode(&body); err != nil || replay.StatusCode != 200 ||
		body.Replay.Title != "Newest" || body.Replay.Published != 150 || body.Replay.Link != "https://www.bilibili.com/video/"+newest {
		t.Fatalf("latest replay %+v status=%d err=%v", body.Replay, replay.StatusCode, err)
	}
}

func TestGuardRosterEndsOnRepeatedUpstreamPage(t *testing.T) {
	pages := 0
	transport := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		var payload string
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			payload = `{"b_3":"fixture","b_4":"fixture"}`
		case "/room/v1/Room/get_info":
			payload = `{"room_id":7002,"uid":7003}`
		case "/xlive/app-room/v2/guardTab/topList":
			pages++
			if pages > 2 {
				t.Error("attempted to fetch past the repeated page")
				return nil, fmt.Errorf("unexpected page")
			}
			payload = `{"list":[{"uid":42,"uname":"Fixture viewer"}]}`
		default:
			return nil, fmt.Errorf("unexpected fixture path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":` + payload + `}`)), Request: r}, nil
	})
	s, err := newServer(Config{DataDir: t.TempDir()}, fstest.MapFS{}, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.allowDiscovered("7002")
	result := runRequest(s, "GET", api+"/live/dashboard/7002/audience?kind=guard", "localhost", "127.0.0.1:8000", nil, nil)
	rows := jsonResponse[[]ranked](t, result, 200)
	if pages != 2 || len(rows) != 1 || string(rows[0].UID) != "42" {
		t.Fatalf("pages=%d rows=%+v", pages, rows)
	}
}

func TestDiscoveryRoomInputParsing(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"21452505", "21452505"},
		{"  21452505 \t\n", "21452505"},
		{"https://live.bilibili.com/21452505", "21452505"},
		{"http://live.bilibili.com/21452505?broadcast_type=0#chat", "21452505"},
		{"live.bilibili.com/21452505/", "21452505"},
		{"https://live.bilibili.com/blanc/21452505?liteVersion=true", "21452505"},
		{"https://live.bilibili.com/h5/21452505", "21452505"},
		{"live.bilibili.com/h5/21452505?from=share", "21452505"},
		{"LIVE.BILIBILI.COM/BLANC/21452505", "21452505"},
		{"快来看直播 https://live.bilibili.com/21452505?share=1", "21452505"},
		{"https://evil.com/live.bilibili.com/21452505", "https://evil.com/live.bilibili.com/21452505"},
		{"not-a-room", "not-a-room"},
	}
	for _, tc := range cases {
		if got := parseDiscoveryRoomInput(tc.raw); got != tc.want {
			t.Fatalf("parseDiscoveryRoomInput(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	transport := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		var payload string
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			payload = `{"b_3":"fixture","b_4":"fixture"}`
		case "/room/v1/Room/get_info":
			if r.URL.Query().Get("room_id") != "21452505" {
				return nil, fmt.Errorf("unexpected room_id %s", r.URL.Query().Get("room_id"))
			}
			payload = `{"room_id":21452505,"uid":7003,"title":"Live Show","live_status":1}`
		case "/live_user/v1/Master/info":
			payload = `{"info":{"uname":"Tester","face":""}}`
		default:
			return nil, fmt.Errorf("unexpected fixture path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":` + payload + `}`)), Request: r}, nil
	})
	s, err := newServer(Config{DataDir: t.TempDir()}, fstest.MapFS{}, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, raw := range []string{
		" http://live.bilibili.com/h5/21452505?from=mobile ",
		"live.bilibili.com/blanc/21452505",
	} {
		q := url.Values{"source": {"room"}, "room_id": {raw}}.Encode()
		res := runRequest(s, "GET", api+"/discovery/rooms?"+q, "localhost", "127.0.0.1:8000", nil, nil)
		body := jsonResponse[struct{ Rooms []roomCard }](t, res, 200)
		if len(body.Rooms) != 1 || body.Rooms[0].ID != "21452505" {
			t.Fatalf("raw=%q got rooms=%+v", raw, body.Rooms)
		}
	}
	bad := runRequest(s, "GET", api+"/discovery/rooms?"+url.Values{"source": {"room"}, "room_id": {"https://evil.com/live.bilibili.com/21452505"}}.Encode(), "localhost", "127.0.0.1:8000", nil, nil)
	if bad.Result().StatusCode != 404 {
		t.Fatalf("expected 404 for forged URL, got %d", bad.Result().StatusCode)
	}
}

func TestDiscoveryFollowedLiveAndRecommendedPagination(t *testing.T) {
	liveFollowingCalls := 0
	areaCalls := 0
	fallbackOnly := false
	transport := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		var payload string
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			payload = `{"b_3":"fixture","b_4":"fixture"}`
		case "/xlive/web-ucenter/user/following":
			liveFollowingCalls++
			if fallbackOnly {
				return &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("err")), Request: r}, nil
			}
			if r.URL.Query().Get("page_size") != "29" {
				return nil, fmt.Errorf("expected page_size=29, got %s", r.URL.Query().Get("page_size"))
			}
			payload = `{"count":210,"live_count":2,"totalPage":8,"list":[` +
				`{"roomid":1001,"uid":501,"uname":"Live One","title":"Singing","face":"","live_status":1},` +
				`{"roomid":1002,"uid":502,"uname":"Live Two","title":"Gaming","face":"","live_status":1},` +
				`{"roomid":1003,"uid":503,"uname":"Offline Three","title":"Off","face":"","live_status":0}]}`
		case "/x/web-interface/nav":
			payload = `{"isLogin":true,"mid":7001,"uname":"Viewer"}`
		case "/x/relation/followings":
			payload = `{"total":1,"list":[{"mid":504,"uname":"Fallback Creator","face":""}]}`
		case "/room/v1/Room/get_status_info_by_uids":
			payload = `{"504":{"room_id":1004,"live_status":1}}`
		case "/room/v3/area/getRoomList":
			areaCalls++
			payload = `{"count":3178,"list":[{"roomid":2001,"uid":601,"uname":"Area Star","title":"Live","face":""}]}`
		default:
			return nil, fmt.Errorf("unexpected fixture path %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":` + payload + `}`)), Request: r}, nil
	})
	s, err := newServer(Config{DataDir: t.TempDir()}, fstest.MapFS{}, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Unauthenticated followed request returns 401 bilibili_login_required.
	unauth := runRequest(s, "GET", api+"/discovery/rooms?source=followed&page=1", "localhost", "127.0.0.1:8000", nil, nil)
	if unauth.Result().StatusCode != 401 {
		t.Fatalf("expected 401 when logged out, got %d", unauth.Result().StatusCode)
	}

	// Sign in via credentials store.
	if err := s.Bili.Change("synthetic-sess", "synthetic-csrf", 0); err != nil {
		t.Fatal(err)
	}

	// Primary live-following path: returns all live rooms with title & accurate has_more=false.
	res := runRequest(s, "GET", api+"/discovery/rooms?source=followed&page=1", "localhost", "127.0.0.1:8000", nil, nil)
	var followed struct {
		Rooms   []roomCard `json:"rooms"`
		HasMore bool       `json:"has_more"`
		Total   int        `json:"total"`
	}
	followed = jsonResponse[struct {
		Rooms   []roomCard `json:"rooms"`
		HasMore bool       `json:"has_more"`
		Total   int        `json:"total"`
	}](t, res, 200)
	if len(followed.Rooms) != 2 || followed.Rooms[0].Title != "Singing" || followed.HasMore || followed.Total != 2 {
		t.Fatalf("unexpected followed live response: %+v", followed)
	}
	// Second immediate call hits 15s cache.
	_ = jsonResponse[map[string]any](t, runRequest(s, "GET", api+"/discovery/rooms?source=followed&page=1", "localhost", "127.0.0.1:8000", nil, nil), 200)
	if liveFollowingCalls != 1 {
		t.Fatalf("expected 1 cached liveFollowing call, got %d", liveFollowingCalls)
	}

	// Fallback path when live-following endpoint fails on another page.
	fallbackOnly = true
	fb := jsonResponse[struct{ Rooms []roomCard }](t, runRequest(s, "GET", api+"/discovery/rooms?source=followed&page=2", "localhost", "127.0.0.1:8000", nil, nil), 200)
	if len(fb.Rooms) != 1 || fb.Rooms[0].ID != "1004" {
		t.Fatalf("expected fallback room 1004, got %+v", fb.Rooms)
	}

	// Recommended area list computes has_more=true from count even without has_more field, and caches 15s.
	rec := jsonResponse[struct {
		Rooms   []roomCard `json:"rooms"`
		HasMore bool       `json:"has_more"`
		Total   int        `json:"total"`
	}](t, runRequest(s, "GET", api+"/discovery/rooms?source=recommended&parent_area_id=9&page=1", "localhost", "127.0.0.1:8000", nil, nil), 200)
	if len(rec.Rooms) != 1 || !rec.HasMore || rec.Total != 3178 {
		t.Fatalf("unexpected recommended response: %+v", rec)
	}
	_ = jsonResponse[map[string]any](t, runRequest(s, "GET", api+"/discovery/rooms?source=recommended&parent_area_id=9&page=1", "localhost", "127.0.0.1:8000", nil, nil), 200)
	if areaCalls != 1 {
		t.Fatalf("expected 1 cached area call, got %d", areaCalls)
	}
}
