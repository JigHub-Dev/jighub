package api_test

import "testing"

func TestBoardItemsMatchingNeedsEditor(t *testing.T) {
	f := setup(t)
	f.withIssues()
	// Sin token no se añade nada.
	if code, _, _ := f.send("POST", "/api/v1/orgs/acme/boards/1/items/matching", "", `{"project":"abierto","query":"is:open"}`); code != 401 && code != 404 {
		t.Fatalf("anónimo: %d", code)
	}
}
