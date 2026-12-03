package bili

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"echocast/internal/playlist"
)

func TestFavoritesLazilyHydrateAtPlayback(t *testing.T) {
	var details atomic.Int32
	client := clientFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/v3/fav/resource/list":
			return mockResponse(r, 200, `{"code":0,"data":{"medias":[{"bvid":"BVTEST123456","title":"Fixture","duration":23,"upper":{"mid":5,"name":"Fixture"}},{"title":"Non-video"}],"has_more":false}}`), nil
		case "/x/web-interface/view":
			details.Add(1)
			return mockResponse(r, 200, `{"code":0,"data":{"pages":[{"cid":442,"duration":23}],"owner":{"mid":5}}}`), nil
		}
		t.Errorf("unexpected path %s", r.URL.Path)
		return mockResponse(r, 404, ""), nil
	})
	rows, err := client.Import(context.Background(), playlist.Source{Kind: "favorites", ID: "8"})
	if err != nil || len(rows) != 1 || rows[0].CID != "" || details.Load() != 0 {
		t.Fatalf("eager detail resolution %v %v", rows, err)
	}
	part, err := client.Hydrate(context.Background(), rows[0])
	if err != nil || part.CID != "442" || details.Load() != 1 {
		t.Fatalf("resolve %v %v", part, err)
	}
}

func TestFavoritesExpandMultiPartVideosAndDegradeGracefully(t *testing.T) {
	var details atomic.Int32
	client := clientFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/x/v3/fav/resource/list":
			return mockResponse(r, 200, `{"code":0,"data":{"medias":[`+
				`{"bvid":"BVMULTI12345","page":2,"title":"Live Set","duration":300,"upper":{"mid":5,"name":"Singer"}},`+
				`{"bvid":"BVFAIL012345","page":3,"title":"Fallback Set","duration":200,"upper":{"mid":5,"name":"Singer"}},`+
				`{"bvid":"BVSINGLE1234","page":1,"title":"Single","duration":100,"upper":{"mid":5,"name":"Singer"}}`+
				`],"has_more":false}}`), nil
		case "/x/web-interface/view":
			details.Add(1)
			if r.URL.Query().Get("bvid") == "BVMULTI12345" {
				return mockResponse(r, 200, `{"code":0,"data":{"title":"Live Set","owner":{"mid":5,"name":"Singer"},"pages":[{"cid":101,"part":"Song A","duration":120},{"cid":102,"part":"Song B","duration":180}]}}`), nil
			}
			return mockResponse(r, 200, `{"code":-404}`), nil
		}
		t.Errorf("unexpected path %s", r.URL.Path)
		return mockResponse(r, 404, ""), nil
	})
	rows, err := client.Import(context.Background(), playlist.Source{Kind: "favorites", ID: "9"})
	if err != nil {
		t.Fatalf("import failed: %v", err)
	}
	if details.Load() != 2 {
		t.Fatalf("expected 2 detail calls (only multi-P entries), got %d", details.Load())
	}
	if len(rows) != 4 {
		t.Fatalf("expected 4 tracks (2 expanded + 1 degraded + 1 single), got %d: %+v", len(rows), rows)
	}
	if rows[0].ID != "BVMULTI12345:101" || rows[1].ID != "BVMULTI12345:102" || rows[0].Title != "Live Set · Song A" || rows[1].Title != "Live Set · Song B" {
		t.Fatalf("multi-P expansion mismatch: %+v %+v", rows[0], rows[1])
	}
	if rows[2].ID != "BVFAIL012345" || rows[3].ID != "BVSINGLE1234" {
		t.Fatalf("degraded/single entries mismatch: %+v %+v", rows[2], rows[3])
	}
}
