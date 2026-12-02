package exporter

import (
	"testing"
	"time"
)

func TestBoundedCoverLRUAndGeneration(t *testing.T) {
	var previews Previews
	first, err := previews.Add(Image{Bytes: make([]byte, 9<<20), Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := previews.Add(Image{Bytes: make([]byte, 9<<20), Generation: 1})
	if _, err := previews.Get(first, 1); err != nil {
		t.Fatal(err)
	}
	third, _ := previews.Add(Image{Bytes: make([]byte, 9<<20), Generation: 1})
	if previews.bytes > 20<<20 {
		t.Fatal("exceeded byte budget")
	}
	if _, err := previews.Get(second, 1); err == nil {
		t.Fatal("did not evict least recently used")
	}
	if _, err := previews.Get(first, 1); err != nil {
		t.Fatal("recent preview removed")
	}
	if _, err := previews.Get(third, 2); err == nil {
		t.Fatal("other account generation accessed preview")
	}
	age := previews.items[first]
	age.Expires = time.Now().Add(-time.Second)
	previews.items[first] = age
	if _, err := previews.Get(first, 1); err == nil {
		t.Fatal("expired preview accessible")
	}
}
