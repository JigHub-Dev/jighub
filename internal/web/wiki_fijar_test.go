package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Fijar lo decide quien mantiene; la fijada sale antes que las demás y al soltarla vuelve a su sitio.
func TestWikiFijarPaginas(t *testing.T) {
	w := newWikiEnv(t)
	w.create(t, "Alfa", "a", "")
	w.create(t, "Zeta", "z", "")
	first := func() string {
		body := expect(t, w.as(w.ana).get(t, wikiBase), http.StatusOK)
		if strings.Index(body, wikiBase+`/zeta"`) < strings.Index(body, wikiBase+`/alfa"`) {
			return "zeta"
		}
		return "alfa"
	}

	expect(t, w.as(w.carla).cpost(t, wikiBase+"/zeta/fijar", url.Values{}), http.StatusForbidden, "quien mantiene")
	if got := first(); got != "alfa" {
		t.Fatalf("sin fijar, primero %s", got)
	}
	expect(t, w.as(w.ana).cpost(t, wikiBase+"/zeta/fijar", url.Values{}), http.StatusSeeOther)
	if got := first(); got != "zeta" {
		t.Errorf("fijada, primero %s", got)
	}
	expect(t, w.as(w.ana).cpost(t, wikiBase+"/zeta/fijar", url.Values{"soltar": {"1"}}), http.StatusSeeOther)
	if got := first(); got != "alfa" {
		t.Errorf("suelta, primero %s", got)
	}
}
