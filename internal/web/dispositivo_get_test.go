package web_test

import (
	"net/http"
	"testing"
)

// Recargar o volver a la dirección de un formulario de /dispositivo lleva a la caja del código, sin aprobar nada.
func TestDispositivoAprobarConGET(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, p := range []string{"/dispositivo/aprobar", "/dispositivo/aprobar?user_code=ABCD-EFGH&alcance=todo&permiso=project.land", "/dispositivo/rechazar"} {
		w := e.get(t, p)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/dispositivo" {
			t.Errorf("GET %s: %d %q", p, w.Code, w.Header().Get("Location"))
		}
	}
}
