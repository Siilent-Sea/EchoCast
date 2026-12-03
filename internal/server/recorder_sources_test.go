package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"echocast/internal/recorder"
)

func TestRecorderRoomChoicesAndCaptureAlternatives(t *testing.T) {
	transport := fixtureTransport(func(r *http.Request) (*http.Response, error) {
		var data string
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			data = `{"b_3":"fixture","b_4":"fixture"}`
		case "/room/v1/Room/get_info":
			data = `{"uid":300,"room_id":200,"live_status":1}`
		case "/live_user/v1/Master/info":
			uid := r.URL.Query().Get("uid")
			room := "200"
			if uid == "200" {
				room = "100"
			}
			data = fmt.Sprintf(`{"info":{"uid":%s,"uname":"Creator %s"},"room_id":%s}`, uid, uid, room)
		case "/xlive/web-room/v2/index/getRoomPlayInfo":
			data = `{"playurl_info":{"playurl":{"stream":[{"protocol_name":"http_stream","format":[{"format_name":"flv","codec":[{"codec_name":"avc","base_url":"/live.flv","url_info":[{"host":"https://fixture.bilivideo.com"}]}]}]},{"protocol_name":"http_hls","format":[{"format_name":"fmp4","codec":[{"codec_name":"avc","base_url":"/live.m3u8","url_info":[{"host":"https://fixture.bilivideo.com"}]}]}]}]}}}`
		default:
			return nil, fmt.Errorf("unavailable fixture endpoint %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":` + data + `}`)), Request: r}, nil
	})
	s, err := newServer(Config{DataDir: t.TempDir(), LocalURL: "http://localhost"}, fstest.MapFS{}, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	add := func(value string) *http.Response {
		return runRequest(s, "POST", api+"/recorder/rooms", "localhost", "127.0.0.1:8000", nil, map[string]any{"expected_revision": 0, "value": value}).Result()
	}
	first := add("200")
	defer first.Body.Close()
	if first.StatusCode != http.StatusConflict {
		t.Fatalf("ambiguous numeric ID: status %d", first.StatusCode)
	}
	chosen := add("https://live.bilibili.com/200")
	defer chosen.Body.Close()
	if chosen.StatusCode != http.StatusCreated {
		t.Fatalf("explicit room: status %d", chosen.StatusCode)
	}
	rooms := s.recorder.Status()
	if len(rooms) != 1 || rooms[0].UID != "300" {
		t.Fatalf("rooms: %+v", rooms)
	}
	for n, want := range []string{"flv", "hls", "flv"} {
		source, err := s.recordingSource(context.Background(), recorder.Room{ID: "200"}, n)
		if err != nil || source.Format != want {
			t.Fatalf("attempt %d source %+v, error %v", n, source, err)
		}
	}
}
