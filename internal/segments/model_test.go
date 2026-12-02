package segments

import (
	"errors"
	"testing"

	"echocast/internal/store"
)

func TestAtomicApplyRejectionDeletionAndUndo(t *testing.T) {
	dir := t.TempDir()
	repo := NewRepository(dir)
	ref := MediaRef{Kind: "bilibili", UID: "1", BVID: "BVTEST123456", CID: "2"}
	a := Candidate{ID: "accepted", Interval: Interval{1000, 5000}, Track: "chapter", Kind: "idle", Source: "auto_detected", Confidence: .7}
	b := Candidate{ID: "rejected", Interval: Interval{5000, 9000}, Track: "chapter", Kind: "idle", Source: "auto_detected", Confidence: .7}
	c := Candidate{ID: "new", Interval: Interval{1100, 4500}, Track: "chapter", Kind: "idle", Source: "auto_detected", Confidence: .7}
	run := AnalysisRun{ID: "run-a", Ref: ref, Phase: "completed", Candidates: []Candidate{a, b, c}}
	if err := store.Atomic(repo.runPath(ref, run.ID), run); err != nil {
		t.Fatal(err)
	}
	set, err := repo.Apply(ref, run.ID, 0, []Decision{{a.ID, "accept"}, {b.ID, "reject"}})
	if err != nil || set.Revision != 1 || len(set.Chapters) != 1 || len(set.Rejected) != 1 {
		t.Fatalf("apply: %+v %v", set, err)
	}
	if _, err := repo.Apply(ref, run.ID, 0, []Decision{{b.ID, "accept"}}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := repo.Apply(ref, run.ID, 1, []Decision{{b.ID, "accept"}}); !errors.Is(err, ErrOverlap) {
		t.Fatalf("rejected resurrected: %v", err)
	}
	if _, err := repo.Apply(ref, run.ID, 1, []Decision{{b.ID, "reject"}, {"unknown", "accept"}}); !errors.Is(err, ErrInput) {
		t.Fatalf("partially invalid apply: %v", err)
	}
	if actual, _ := repo.Get(ref); actual.Revision != 1 {
		t.Fatalf("invalid transaction advanced revision: %d", actual.Revision)
	}
	set, err = repo.Put(ref, 1, nil, nil, []int64{2750}, false)
	if err != nil || len(set.Deleted) != 1 {
		t.Fatalf("deletion: %+v %v", set, err)
	}
	if _, err := repo.Apply(ref, run.ID, 2, []Decision{{c.ID, "accept"}}); !errors.Is(err, ErrOverlap) {
		t.Fatalf("deleted interval returned: %v", err)
	}
	repo = NewRepository(dir)
	set, err = repo.Put(ref, 2, nil, nil, nil, true)
	if err != nil || set.Revision != 3 || len(set.Chapters) != 1 || len(set.Marks) != 0 {
		t.Fatalf("undo deletion: %+v %v", set, err)
	}
	set, err = repo.Put(ref, 3, nil, nil, nil, true)
	if err != nil || set.Revision != 4 || len(set.Chapters) != 0 || len(set.Rejected) != 0 {
		t.Fatalf("undo apply: %+v %v", set, err)
	}
}
