package api_test

import "testing"

// Las insignias y los feeds de un privado no existen para quien no lo lee; en uno público salen sin cuenta.
func TestInsigniasYFeedsPorLaAPI(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/badges", ""); code != 404 {
		t.Errorf("privado sin token: %d", code)
	}
	code, got, _, _ := f.get("/api/v1/projects/acme/abierto/badges", "")
	if code != 200 {
		t.Fatalf("público anónimo: %d %v", code, got)
	}
	badges, _ := got["badges"].([]any)
	feeds, _ := got["feeds"].([]any)
	if got["public"] != true || len(badges) != 3 || len(feeds) < 3 {
		t.Errorf("insignias y feeds: %v", got)
	}
}
