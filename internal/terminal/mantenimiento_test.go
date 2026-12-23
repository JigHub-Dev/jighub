package terminal

import (
	"net/http"
	"strings"
	"testing"
)

// Lo que escribe durante el mantenimiento le llega a jh con el aviso, no como un 503 sin explicación.
func TestErrorDeMantenimiento(t *testing.T) {
	r := &respuesta{estado: http.StatusServiceUnavailable, cab: http.Header{"Retry-After": {"120"}},
		datos: []byte(`{"error":{"code":"maintenance","message":"volvemos a las 9"}}`)}
	f := errorAPI(r)
	if f.salida != salidaServidor || !strings.HasPrefix(f.msg, "volvemos a las 9 (maintenance)") || !strings.Contains(f.msg, "Espera 120 s") {
		t.Fatalf("%d %q", f.salida, f.msg)
	}
}
