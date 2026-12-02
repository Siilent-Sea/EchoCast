package radio

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestImmutableHashScheduleAndProjection(t *testing.T) {
	a := Part{UID: "1", BVID: "a", CID: "1", Duration: 30, Published: 100}
	b := Part{UID: "1", BVID: "b", CID: "2", Duration: 20, Published: 100}
	c := Part{UID: "1", BVID: "c", CID: "3", Duration: 70, Published: 102}
	input := []Part{b, a, {BVID: "invalid", CID: "1"}}
	rev := Build(input, "shuffle", "seed", 200)
	want := []Part{a, b}
	hash := func(p Part) string { return fmt.Sprintf("%x", sha256.Sum256([]byte("seed"+p.BVID+p.CID))) }
	slices.SortFunc(want, func(a, b Part) int {
		if hash(a) < hash(b) {
			return -1
		}
		return 1
	})
	if rev.Total != 50 || !slices.Equal(rev.Parts, want) {
		t.Fatalf("invalid schedule: %+v", rev)
	}
	input[0].Duration = 0
	if rev.Parts[0].Duration == 0 || rev.Parts[1].Duration == 0 {
		t.Fatal("input mutation changed revision")
	}
	expanded := Build([]Part{a, b, c}, "shuffle", "seed", 200)
	kept := slices.DeleteFunc(slices.Clone(expanded.PartIDs), func(id string) bool { return id == c.ID() })
	if !slices.Equal(kept, rev.PartIDs) || expanded.ID == rev.ID {
		t.Fatal("adding a part changed existing order or retained revision ID")
	}
	guide := rev.Guide(time.Unix(255, 0), "full")
	i, offset := rev.Clock(255)
	if i != 0 || offset != 5 || len(guide) != 2 || guide[0].ID() != rev.PartIDs[0] || guide[0].Start != 250 {
		t.Fatalf("clock=%d,%d guide=%+v", i, offset, guide)
	}
	empty := Build(nil, "shuffle", "seed", 0)
	if i, off := empty.Clock(500); i != -1 || off != 0 || len(empty.Guide(time.Now(), "72h")) != 0 {
		t.Fatal("empty schedule projected an item")
	}
}

func TestLoopPrecedence(t *testing.T) {
	for _, example := range []struct {
		i, size int
		loop    Loop
		auto    bool
		want    int
	}{
		{1, 2, Off, false, -1}, {0, 2, Off, true, 1}, {1, 2, Off, true, -1}, {1, 2, Single, false, 1}, {1, 2, List, true, 0}, {1, 2, List, false, -1},
		{0, 2, Random, true, 1}, {0, 2, Random, false, -1}, {0, 0, List, true, -1},
	} {
		if got := Next(example.i, example.size, example.loop, example.auto); got != example.want {
			t.Errorf("%+v => %d", example, got)
		}
	}
}
