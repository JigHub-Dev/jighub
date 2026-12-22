package web_test

import (
	"net/url"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
)

// JIGHUB_SIGNUP_DOMAINS también vale para el alta con correo y passkey: el código demuestra la dirección, no que sea de la
// empresa.
func TestPuertaAltaConCorreoSoloDominios(t *testing.T) {
	p := newPuerta(t, "open", true, true, func(c *config.Config) { c.SignupDomains = []string{"empresa.com"} })
	goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"intruso@otra.com"}}), "/registro/codigo")
	goesTo(t, p.send(t, "/registro/codigo", url.Values{"codigo": {p.code(t)}}), "/registro/cuenta")
	w := p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"intruso"}`))
	if w.Code == 200 { // lo que haría su navegador
		w = register(t, p, "/registro/cuenta/inicio", "/registro/cuenta/fin", map[string]string{"handle": "intruso"})
	}
	if w.Code != 400 || p.jar[auth.CookieName] != nil {
		t.Errorf("alta con un correo de fuera: %d %s", w.Code, w.Body.String())
	}
	if n := p.cuenta(t, `SELECT count(*) FROM users`); n != 1 {
		t.Fatalf("cuentas: %d (solo la del dueño)", n)
	}

	clear(p.jar)
	p.signUp(t, "ana@empresa.com", "ana")
}
