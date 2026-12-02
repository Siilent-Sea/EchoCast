package desktop

import "testing"

func TestBookmarkAllowlist(t *testing.T) {
	good, err := Bookmark("echocast://open?view=recorder")
	if err != nil || good != "#recorder" {
		t.Fatalf("accepted bookmark %q: %v", good, err)
	}
	for _, bad := range []string{"https://example.org", "echocast://evil", "echocast://open?view=https://example.org", "echocast://open?view=%23bad"} {
		if _, err := Bookmark(bad); err == nil {
			t.Fatal("allowed invalid bookmark")
		}
	}
}
