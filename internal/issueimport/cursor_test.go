package issueimport

import (
	"net/url"
	"testing"
)

// Con cursor no se calcula ningún número de página; sin él, la página pequeña empieza donde empezaba la grande.
func TestSmallerPageKeepsItsPlace(t *testing.T) {
	q := url.Values{"per_page": {"100"}, "page": {"3"}}
	if !smaller(q) || q.Get("per_page") != "10" || q.Get("page") != "21" {
		t.Fatalf("por número: %v", q)
	}
	q = url.Values{"per_page": {"100"}, "page": {"3"}, "after": {"abc"}}
	if !smaller(q) || q.Get("page") != "" || q.Get("after") != "abc" {
		t.Fatalf("con cursor: %v", q)
	}
}

func TestCursorListsAreNotRenumbered(t *testing.T) {
	for _, name := range []string{"after", "cursor", "id_after"} {
		q := url.Values{"per_page": {"100"}, "page": {"3"}, name: {"abc"}}
		if !smaller(q) || q.Get("page") != "" {
			t.Fatalf("%s: %v", name, q)
		}
		q.Set("per_page", "1")
		if skip(q) {
			t.Fatalf("%s: con cursor no se sabe cuál es el siguiente", name)
		}
	}
}
