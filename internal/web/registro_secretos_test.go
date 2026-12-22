package web_test

import (
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/obs"
)

// La línea que se anota por cada petición no lleva el token de la ruta ni el de la consulta.
func TestRequestLogHidesAddressTokens(t *testing.T) {
	e := newEnv(t)
	var log registroDePrueba
	old := slog.Default()
	slog.SetDefault(obs.NewLogger("json", &log))
	defer slog.SetDefault(old)

	const secret = "c2VjcmV0by1kZS1wcnVlYmE_123"
	// ruta es lo que anota la línea de la petición (sin consulta); tapada, cómo queda la dirección entera cuando la lleva un error.
	cases := []struct{ path, ruta, tapada string }{
		{"/invitacion/" + secret, "/invitacion/***", "/invitacion/***"},
		{"/recuperar?t=" + secret, "/recuperar", "/recuperar?t=***"},
		{"/avisos/baja?t=" + secret, "/avisos/baja", "/avisos/baja?t=***"},
		{"/ajustes/avisos/confirmar?t=" + secret, "/ajustes/avisos/confirmar", "/ajustes/avisos/confirmar?t=***"},
		{"/entrar?volver=%2Finvitacion%2F" + secret, "/entrar", "/entrar?volver=%2Finvitacion%2F***"},
	}
	for _, c := range cases {
		e.get(t, c.path)
		slog.Warn("un error con la dirección entera", "error", &url.Error{Op: "Get", URL: origin + c.path, Err: errors.New("corte")})
	}
	out := log.String()
	if strings.Contains(out, secret) {
		t.Errorf("el registro lleva el token:\n%s", out)
	}
	for _, c := range cases {
		for _, want := range []string{`"ruta":"` + c.ruta + `"`, origin + c.tapada} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: falta %q:\n%s", c.ruta, want, out)
			}
		}
	}
}
