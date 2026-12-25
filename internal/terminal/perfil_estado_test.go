package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «perfil editar» cambia lo que se da: el resto del estado, que el servidor reemplaza entero, se queda como estaba.
func TestPerfilEditarGuardaElRestoDelEstado(t *testing.T) {
	var mandado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			b, _ := io.ReadAll(r.Body)
			mandado = string(b)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"handle":"ana","status":{"message":"de viaje","availability":"ocupada","expires_at":"2030-01-02T00:00:00Z"}}`)
	}))
	defer srv.Close()
	code, _, errs := correr(conSesion(t, srv.URL), "perfil", "editar", "--disponibilidad", "fuera")
	if code != salidaBien {
		t.Fatalf("%d %s", code, errs)
	}
	for _, quiero := range []string{`"message":"de viaje"`, `"availability":"fuera"`, `"expires":"hasta-1893542400"`} {
		if !strings.Contains(mandado, quiero) {
			t.Errorf("falta %s en %s", quiero, mandado)
		}
	}
}
