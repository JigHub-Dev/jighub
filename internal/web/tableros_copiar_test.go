package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Copiar un tablero pide lo mismo que crearlo; la copia nace privada.
func TestCopiarTableroWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/tableros"
	if w := e.cpost(t, base, url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	e.cpost(t, base+"/1/items", url.Values{"borrador": {"Idea suelta"}})
	if b := body(e.get(t, base+"/1/ajustes")); !strings.Contains(b, "Copiar este tablero") {
		t.Fatal("los ajustes no ofrecen copiar")
	}
	w := e.cpost(t, base+"/1/copiar", url.Values{"titulo": {"Plan nuevo"}, "borradores": {"1"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != base+"/2" {
		t.Fatalf("copiar: %d %s", w.Code, w.Header().Get("Location"))
	}
	if b := body(e.get(t, base+"/2")); !strings.Contains(b, "Plan nuevo") || !strings.Contains(b, "Idea suelta") {
		t.Fatal("la copia no lleva el borrador")
	}
	var vis string
	if err := e.pool(t).QueryRow(t.Context(), "SELECT visibility FROM boards WHERE number = 2").Scan(&vis); err != nil || vis != "private" {
		t.Fatalf("visibilidad = %q %v", vis, err)
	}
}
