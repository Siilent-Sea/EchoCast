package dashboard

import (
	"errors"
	"testing"
	"time"

	"echocast/internal/danmaku"
	"echocast/internal/store"
)

func TestLiveSnapshotCutoffQueueAndPaidAccounting(t *testing.T) {
	var hub Hub
	start := time.Unix(2000, 0)
	initial := hub.Open("1", start)
	hub.Backfill("1", []danmaku.Event{
		{Type: "SUPER_CHAT_MESSAGE", ID: "old", TS: 1879, Coin: 5000},
		{Type: "SUPER_CHAT_MESSAGE", ID: "valid", TS: 1880, Coin: 12000},
		{Type: "SUPER_CHAT_MESSAGE", ID: "valid", TS: 1881, Coin: 12000},
	})
	hub.Ingest("1", danmaku.Event{Type: "SUPER_CHAT_MESSAGE", ID: "valid", TS: 2010, Coin: 12000})
	hub.Ingest("1", danmaku.Event{Type: "SEND_GIFT_V2", ID: "same-tid", Coin: 1000})
	hub.Ingest("1", danmaku.Event{Type: "SEND_GIFT", ID: "same-tid", Coin: 1000})
	hub.Ingest("1", danmaku.Event{Type: "SEND_GIFT", ID: "free", Coin: 0})
	hub.Ingest("1", danmaku.Event{Type: "GUARD_ROSTER", ID: "roster", Coin: 10000})
	for _, typ := range []string{"INTERACT_WORD", "INTERACT_WORD_V2"} {
		hub.Ingest("1", danmaku.Event{Type: typ, UID: "7", TS: 2300})
	}
	got := hub.Open("1", start)
	if len(got.SuperChats) != 1 || got.SuperChats[0].Yuan != 12 || len(got.Gifts) != 1 || got.Gifts[0].Yuan != 1 || got.Gold != 1000 || len(got.Entries) != 1 {
		t.Fatalf("wrong aggregate %+v", got)
	}
	if err := hub.Mark("1", "valid", false); err != nil {
		t.Fatal(err)
	}
	if !hub.Open("1", start).SuperChats[0].Read {
		t.Fatal("mark read lost")
	}
	queued, err := hub.Queue("1", initial.Revision, "add", "", "Fixture Song", "Fixture")
	if err != nil || len(queued.Requests) != 1 || queued.Requests[0].State != "pending" {
		t.Fatalf("queue: %v %v", queued, err)
	}
	id := queued.Requests[0].ID
	if _, err := hub.Queue("1", 0, "approve", id, "", ""); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale queue mutation %v", err)
	}
	for _, example := range []struct{ action, want string }{{"approve", "approved"}, {"next", "playing"}, {"next", "played"}} {
		queued, err = hub.Queue("1", queued.Revision, example.action, id, "", "")
		if err != nil || queued.Requests[0].State != example.want {
			t.Fatalf("%s: %v %v", example.action, queued, err)
		}
	}
	if _, err := hub.Queue("1", queued.Revision, "approve", id, "", ""); !errors.Is(err, ErrTransition) {
		t.Fatal("played request was re-approved")
	}
}
