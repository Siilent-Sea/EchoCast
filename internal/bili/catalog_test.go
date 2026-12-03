package bili

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestFreshCatalogBypassesCheckpointAndMetadata(t *testing.T) {
	var indexCalls, detailCalls atomic.Int32
	client := clientFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/series/archives":
			indexCalls.Add(1)
			return mockResponse(r, 200, `{"code":0,"data":{"archives":[{"bvid":"BVTEST123456"}],"page":{"total":1}}}`), nil
		case "/x/web-interface/view":
			revision := detailCalls.Add(1)
			return mockResponse(r, 200, fmt.Sprintf(`{"code":0,"data":{"title":"archive %d","pubdate":100,"owner":{"mid":7},"pages":[{"cid":9,"duration":90,"page":2},{"cid":10,"duration":80,"page":1}]}}`, revision)), nil
		default:
			t.Errorf("unexpected URL %s", r.URL.Path)
			return mockResponse(r, 404, ""), nil
		}
	})
	dir := t.TempDir()
	channel := Channel{UID: "7", Source: "series:1"}
	for _, test := range []struct {
		fresh bool
		title string
		calls int32
	}{
		{false, "archive 1", 1}, {false, "archive 1", 1}, {true, "archive 2", 2},
	} {
		catalog, err := client.Catalog(context.Background(), channel, dir, test.fresh)
		if err != nil || len(catalog) != 2 || catalog[0].CID != "10" || catalog[0].Page != 1 || catalog[1].Page != 2 || catalog[0].Title != test.title || indexCalls.Load() != test.calls || detailCalls.Load() != test.calls {
			t.Fatalf("fresh=%v catalog=%+v index=%d detail=%d err=%v", test.fresh, catalog, indexCalls.Load(), detailCalls.Load(), err)
		}
	}
}
