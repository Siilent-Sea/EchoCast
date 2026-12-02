package playlist

import (
	"testing"
)

func TestDictionaryOverrideAndFilterAxes(t *testing.T) {
	a := Track{ID: "video", Title: "中文 Jazz", Artist: "Person"}
	if got := a.Effective(Tags{}); got.Language != "Chinese" || got.Style != "Jazz" || got.Vocalist != "Person" {
		t.Fatalf("dictionary %+v", got)
	}
	a.Tags = Tags{Vocalist: "Manual"}
	a.Tags = a.Effective(Tags{Style: "Rock"})
	b := Track{ID: "another", Tags: Tags{Language: "Japanese", Style: "Rock", Vocalist: "Manual"}}
	filters := Filters([]Track{a, b})
	if len(filters) != 1 || len(filters["language"]) != 2 {
		t.Fatalf("filter axes %+v", filters)
	}
	d := Library{}
	first, err := d.Create("Songs")
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.Create("Songs")
	if err != nil || first.Name != "Songs" || second.Name != "Songs (2)" {
		t.Fatalf("create %v %v", second, err)
	}
	p, _ := d.List(first.ID)
	source := Source{Kind: "favorites", ID: "4"}
	p.Ingest(source, []Track{{ID: "video", Tags: Tags{Style: "Rock"}, Favorite: true, CID: "123"}})
	p.Ingest(source, []Track{{ID: "video", Title: "Updated"}})
	if len(p.Sources) != 1 || len(p.Tracks) != 1 || p.Tracks[0].CID != "123" || !p.Tracks[0].Favorite || p.Tracks[0].Tags.Style != "Rock" {
		t.Fatalf("refresh clobbered track %+v", p)
	}
}
