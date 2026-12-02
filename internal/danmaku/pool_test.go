package danmaku

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"echocast/internal/bili"
	"echocast/internal/store"
)

type unavailableTransport struct{}

func (unavailableTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, context.Canceled
}
func TestViewerRoomCapAndRecorderPriority(t *testing.T) {
	cred, err := store.OpenCredentials(filepath.Join(t.TempDir(), "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	hub := New(context.Background(), bili.New(cred, unavailableTransport{}))
	defer hub.Close()
	tracks := map[string]<-chan Event{}
	for i := 1; i <= 6; i++ {
		id := fmt.Sprint(i)
		v, stop, err := hub.Overlay(Key{Room: id})
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		tracks[id] = v
	}
	if _, _, err := hub.Overlay(Key{Room: "7"}); err != ErrCapacity {
		t.Fatalf("seventh viewer entered pool: %v", err)
	}
	_, stop, err := hub.Subscribe(Key{Room: "7", Guest: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	timer := time.After(time.Second)
	for {
		select {
		case e := <-tracks["1"]:
			if e.Type == "room_capacity" {
				return
			}
		case <-timer:
			t.Fatal("oldest viewer did not get capacity notification")
		}
	}
}
