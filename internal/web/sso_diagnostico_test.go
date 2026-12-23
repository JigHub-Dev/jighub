package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/auth"
)

// Una entrada rechazada la ve la dueña en la pantalla del SSO, con el motivo y qué revisar; nadie más.
func TestSSOEntradasRechazadasEnLaPantalla(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	e.idp.Subject = "sub-fuera"
	e.idp.Claims["email"] = "eva@ajena.test"
	e.flow(t, "/sso/"+ssoRef+"/entrar")

	w := e.do(t, http.MethodGet, "/orgs/equipo/seguridad/sso", nil, e.cookie)
	expect(t, w, http.StatusOK)
	for _, want := range []string{"Entradas rechazadas", "admitido en la conexión"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("falta %q", want)
		}
	}
	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	ses := cookieOf(e.flow(t, "/sso/"+ssoRef+"/entrar"), auth.CookieName)
	if ses == nil {
		t.Fatal("no entró")
	}
	if w := e.do(t, http.MethodGet, "/orgs/equipo/seguridad/sso", nil, ses); w.Code == http.StatusOK {
		t.Errorf("una persona que no es dueña ve el diagnóstico: %d", w.Code)
	}
}
