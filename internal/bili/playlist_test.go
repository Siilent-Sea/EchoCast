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
