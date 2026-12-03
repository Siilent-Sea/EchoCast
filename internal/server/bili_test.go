package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"echocast/internal/bili"
	"echocast/internal/store"
)

func TestBilibiliOnboardingAndLoginRoutes(t *testing.T) {
	dir := t.TempDir()
	var fingerprints atomic.Int32
	var sendCalls atomic.Int32
	var qrPolls atomic.Int32
	transport := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		var data string
		headers := make(http.Header)
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			if r.Header.Get("Cookie") != "" {
				t.Error("fingerprint endpoint received credentials")
			}
			fingerprints.Add(1)
			data = `{"b_3":"synthetic-device","b_4":"synthetic-secondary"}`
		case "/x/passport-login/web/qrcode/generate":
			data = `{"url":"https://passport.bilibili.com/synthetic","qrcode_key":"synthetic-qr"}`
		case "/x/passport-login/web/qrcode/poll":
			attempt := qrPolls.Add(1)
			if r.URL.Query().Get("qrcode_key") != "synthetic-qr" {
				t.Error("QR endpoint did not receive provider key")
			}
			if attempt <= 2 {
				data = `{"code":86090}`
				break
			}
			data = `{"code":0}`
			headers.Add("Set-Cookie", "SESSDATA=synthetic-session; Path=/; Secure")
			headers.Add("Set-Cookie", "bili_jct=synthetic-csrf; Path=/; Secure")
		case "/x/web-interface/nav":
			if !strings.Contains(r.Header.Get("Cookie"), "SESSDATA=synthetic-session") {
				t.Error("account not used after QR")
			}
			data = `{"isLogin":true,"mid":7001,"uname":"Fixture Viewer","vipType":2}`
		case "/room/v1/Room/get_info":
			data = `{"uid":7003,"room_id":7002,"live_status":1,"title":"Fixture Room","online":17}`
		case "/live_user/v1/Master/info":
			uid := r.URL.Query().Get("uid")
			data = fmt.Sprintf(`{"info":{"uid":%s,"uname":"Fixture %s"},"room_id":7002}`, uid, uid)
		case "/x/polymer/web-space/seasons_series_list":
			data = `{"items_lists":{"series_list":[{"meta":{"series_id":31,"name":"Series"}}],"seasons_list":[{"meta":{"season_id":41,"name":"Season"}}],"page":{"total":2}}}`
		case "/x/relation/followings":
			if r.URL.Query().Get("pn") != "65" || r.URL.Query().Get("vmid") != "7001" {
				t.Errorf("incorrect following page query: %s", r.URL.RawQuery)
			}
			data = `{"total":3900,"list":[{"mid":7003,"uname":"Fixture Creator"},{"mid":7003,"uname":"Duplicate"}]}`
		case "/room/v1/Room/get_status_info_by_uids":
			data = `{"7003":{"room_id":7002,"live_status":1}}`
		case "/xlive/web-room/v2/index/getRoomPlayInfo":
			data = `{"playurl_info":{"playurl":{"stream":[{"protocol_name":"http_stream","format":[{"format_name":"flv","codec":[{"codec_name":"avc","current_qn":400,"base_url":"/room.flv","url_info":[{"host":"https://fixture.bilivideo.com","extra":"?token=synthetic"}]}]}]},{"protocol_name":"http_hls","format":[{"format_name":"fmp4","codec":[{"codec_name":"avc","current_qn":400,"base_url":"/room.m3u8","url_info":[{"host":"https://fixture.bilivideo.com","extra":"?token=synthetic"}]}]}]}]}}}`
		case "/xlive/web-ucenter/v2/emoticon/GetEmoticons":
			data = `{"data":[{"pkg_id":1,"pkg_name":"General","emoticons":[{"emoticon_id":8,"emoticon_unique":"fixture-emoji","emoji":"fixture","url":"https://i.hdslb.com/fixture.png","perm":1}]},{"pkg_id":2,"pkg_name":"Room","emoticons":[{"emoticon_unique":"fixture-locked","emoji":"locked","perm":0}]}]}`
		case "/msg/send":
			sendCalls.Add(1)
			if r.Method != "POST" || r.Header.Get("Origin") != "https://live.bilibili.com" {
				t.Error("send did not use live POST")
			}
			if err := r.ParseForm(); err != nil || r.Form.Get("dm_type") != "1" || r.Form.Get("csrf") != "synthetic-csrf" || r.Form.Get("msg") != "fixture-emoji" {
				t.Error("send did not carry the verified emoticon and CSRF")
			}
			var options bili.Emoticon
			if err := json.Unmarshal([]byte(r.Form.Get("emoticonOptions")), &options); err != nil || options.PackageID != 1 || options.PackageName != "General" ||
				options.ID != 8 || options.Key != "fixture-emoji" || options.Label != "fixture" || options.Image != "https://i.hdslb.com/fixture.png" {
				t.Errorf("incorrect structured emoticon options: %+v (%v)", options, err)
			}
			data = `{}`
		case "/x/series/archives":
			data = `{"archives":[],"page":{"total":0}}`
		case "/x/polymer/web-space/seasons_archives_list":
			data = `{"archives":[],"page":{"total":0}}`
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: headers, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":` + data + "}")), Request: r}, nil
	})
	profile, err := store.OpenProfile(filepath.Join(dir, "profile"))
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	var logs bytes.Buffer
	s, err := newServer(Config{DataDir: profile.Dir, Logger: log.New(&logs, "", 0)}, fstest.MapFS{}, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		return runRequest(s, method, api+path, "localhost", "127.0.0.1:8000", nil, body)
	}
	qr := jsonResponse[map[string]string](t, do("POST", "/auth/qr/generate", nil), 200)
	if !strings.HasPrefix(qr["image"], "data:image/png;") || qr["id"] == "synthetic-qr" {
		t.Fatal("QR not brokered as local image")
	}
	poll := func() map[string]int {
		return jsonResponse[map[string]int](t, do("GET", "/auth/qr/poll?id="+qr["id"], nil), 200)
	}
	for range 2 {
		if poll()["code"] != 86090 || s.Bili.Generation() != 0 {
			t.Fatal("waiting for phone confirmation must not switch account")
		}
	}
	auth := poll()
	if auth["code"] != 0 || auth["account_gen"] != 1 || s.Bili.Generation() != 1 {
		t.Fatal("QR did not activate credentials")
	}
	retry := poll()
	if retry["code"] != 0 || retry["account_gen"] != 1 || s.Bili.Generation() != 1 || qrPolls.Load() != 3 {
		t.Fatal("a browser retry must return the saved result without consuming the QR again")
	}
	if strings.Count(logs.String(), "bilibili_qr_scanned") != 1 || strings.Count(logs.String(), "bilibili_qr_session_saved") != 1 ||
		strings.Contains(logs.String(), "synthetic-") || strings.Contains(logs.String(), qr["id"]) {
		t.Fatal("QR logs must report transitions once and omit private data")
	}
	status := jsonResponse[map[string]any](t, do("GET", "/auth/status", nil), 200)
	if status["logged_in"] != true || status["uid"] != "7001" {
		t.Fatal("missing account identity")
	}
	data := jsonResponse[struct {
		Options []bili.Channel `json:"options"`
	}](t, do("POST", "/channels/probe", map[string]string{"value": "7002"}), 200)
	if len(data.Options) != 2 || data.Options[0].UID != "7002" || data.Options[1].UID != "7003" || len(data.Options[1].Sources) != 2 {
		t.Fatalf("UID/room/source disambiguation: %+v", data.Options)
	}
	follow := jsonResponse[struct {
		Items []bili.Channel
		Total int
	}](t, do("GET", "/channels/followings?page=65", nil), 200)
	if len(follow.Items) != 1 || follow.Total != 3900 {
		t.Fatal("following pages truncated or duplicate")
	}
	result := jsonResponse[map[string]int](t, do("POST", "/channels/batch-import", map[string]any{"uids": []string{"7003", "7003"}, "expected_revision": 0}), 201)
	if result["added"] != 1 {
		t.Fatal("batch import did not deduplicate")
	}
	for _, entry := range []struct{ arg, want string }{{"0", "ws-flv"}, {"1", "hls"}} {
		plan := jsonResponse[bili.Plan](t, do("GET", "/live/playplan?room_id=7002&native_hls="+entry.arg, nil), 200)
		if plan.Transport != entry.want || len(plan.Fallbacks) == 0 || strings.Contains(plan.Handle, "token") {
			t.Fatalf("live plan %+v", plan)
		}
	}
	list := jsonResponse[[]bili.Emoticon](t, do("GET", "/live/emoticons?room_id=7002", nil), 200)
	if len(list) != 2 || list[0].PackageName != "General" || list[1].PackageID != 2 || list[1].Permitted != 0 || !strings.HasPrefix(list[0].Image, "/api/v1/proxy/image/") {
		t.Fatal("emoticon data or permission missing")
	}
	locked := do("POST", "/live/send", map[string]string{"room_id": "7002", "emoticon": "fixture-locked"})
	if locked.Code != 403 {
		t.Fatalf("locked emoticon HTTP %d", locked.Code)
	}
	payload := map[string]string{"room_id": "7002", "emoticon": "fixture-emoji"}
	if out := do("POST", "/live/send", payload); out.Code != 204 {
		t.Fatalf("send fixture status %d body=%s", out.Code, out.Body)
	}
	if out := do("POST", "/live/send", payload); out.Code != 429 {
		t.Fatalf("repeat floor fixture status %d", out.Code)
	}
	if sendCalls.Load() != 1 || fingerprints.Load() != 1 {
		t.Fatalf("send=%d fingerprint=%d", sendCalls.Load(), fingerprints.Load())
	}
	credentials, err := store.OpenCredentials(filepath.Join(profile.Dir, "credentials.json"))
	if err != nil || credentials.Read().Buvid3 != "synthetic-device" {
		t.Fatal("device identity not persisted")
	}
	for index, source := range []string{"series:31", "season:41"} {
		v := do("PATCH", "/channels/7003", map[string]any{"expected_revision": index + 1, "source": source})
		if v.Code != 200 {
			t.Fatalf("source override: %d %s", v.Code, v.Body)
		}
	}
}
