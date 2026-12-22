package web_test

import (
	"net/http"
	"strings"
	"testing"
)

// La vista previa de un CSV dice con qué tipo entra cada valor y cuáles no existen aquí.
func TestVistaPreviaCSVDiceLosTipos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.upload(t, "/equipo/jig/issues/importar/csv", []byte("Summary,Issue Type\nuno,Bug\ndos,Epic\n"))
	at := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(at, "/equipo/jig/issues/importar/csv/") {
		t.Fatalf("subir: %d %q", w.Code, at)
	}
	expect(t, e.get(t, at), 200, "entra como Error", "«Epic»", "aquí no existe", `name="y" value="1"`)
	// Sin columna elegida no se habla de tipos.
	if body := e.get(t, at+"?v=1&t=0&y=-1").Body.String(); strings.Contains(body, "entra como") {
		t.Error("habla de tipos sin columna")
	}
}
