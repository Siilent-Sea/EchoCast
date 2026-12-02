package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"testing"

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
