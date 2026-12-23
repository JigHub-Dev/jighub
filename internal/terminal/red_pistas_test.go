package terminal

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestErroresDeSesionYRedDicenQueHacer(t *testing.T) {
	f := errorAPI(&respuesta{estado: http.StatusUnauthorized, datos: []byte(`{"error":{"code":"invalid_token","message":"El token no vale."}}`), cab: http.Header{}})
	if f.salida != salidaSesion || !strings.Contains(f.msg, "jh entrar <dirección>") || !strings.Contains(f.msg, "--con-token") {
		t.Errorf("401: salida=%d %q", f.salida, f.msg)
	}
	f = errorAPI(&respuesta{estado: http.StatusForbidden, datos: []byte(`{"error":{"code":"forbidden","message":"No."}}`), cab: http.Header{}})
	if strings.Contains(f.msg, "Vuelve a entrar") {
		t.Errorf("403 no es la sesión: %q", f.msg)
	}
	f = errorAPI(&respuesta{estado: http.StatusForbidden, datos: []byte(`{"error":{"code":"","message":"No.","request_id":"req_1"}}`), cab: http.Header{}})
	if f.msg != "No. (petición req_1)" {
		t.Errorf("sin código no queda un hueco: %q", f.msg)
	}
	f = errorAPI(&respuesta{estado: http.StatusUnprocessableEntity, datos: []byte(`{"error":{"code":"invalid_agent","message":"di con qué nombre trabajas"}}`), cab: http.Header{}})
	if !strings.Contains(f.msg, "--agente NOMBRE") {
		t.Errorf("sin nombre de agente: %q", f.msg)
	}
	if got := pistaRed(&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host"}}); !strings.Contains(got, "no se resuelve") {
		t.Errorf("nombre: %q", got)
	}
	if got := pistaRed(errors.New("connection refused")); !strings.Contains(got, "Comprueba la red") {
		t.Errorf("otro: %q", got)
	}
	if got := pistaRed(context.Canceled); got != "" {
		t.Errorf("cortada por quien la pidió: %q", got)
	}
}

// Un 5xx de jighub dice si pudo quedar hecho, y una escritura que no se puede repetir a ciegas no se repite sola.
func TestUnFalloNuestroDiceSiSeAplico(t *testing.T) {
	datos := []byte(`{"error":{"code":"unavailable","message":"No.","request_id":"r1","applied":"unknown","retry":{"safe":false}}}`)
	r := &respuesta{estado: http.StatusServiceUnavailable, datos: datos, cab: http.Header{"Retry-After": {"5"}}}
	f := errorAPI(r)
	if !strings.Contains(f.msg, "Puede que sí se haya aplicado") || !strings.Contains(f.msg, "petición r1") || f.espera != 0 {
		t.Fatalf("%q (espera %d)", f.msg, f.espera)
	}
	if _, porque := pideEsperar(r, false); porque != "" {
		t.Fatalf("se repetiría sola: %q", porque)
	}
}
