package web

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCuentaNuevaLlegaASusPrimerosPasos(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/registro/fin", nil)
	if got := newAccountDest(r); got != "/bienvenida" {
		t.Errorf("destino de una cuenta nueva: %q", got)
	}
	r.AddCookie(&http.Cookie{Name: vbase.ReturnCookie, Value: "L29hdXRo"})
	if got := newAccountDest(r); got != "/proyectos" {
		t.Errorf("con algo que se iba a abrir debe pasar por /proyectos, que lo retoma: %q", got)
	}
}

func TestActividadSeLeeEnEspanol(t *testing.T) {
	if got := auditResource("user", "ana"); got != "cuenta ana" {
		t.Errorf("recurso: %q", got)
	}
	if got := auditResource("invitation", "5cdb54db-8748-45f3-a09f-fe0ca86d1cee"); got != "invitación" {
		t.Errorf("un identificador interno no se enseña: %q", got)
	}
	if got := auditResource("auth", "recuperacion"); got != "entrada por enlace de recuperación" {
		t.Errorf("entrada: %q", got)
	}
	if got := auditDetail([]byte(`{"método":"recuperacion","proyectos":0,"via":"totp"}`)); got != "método: código de recuperación · vía: app de autenticación" {
		t.Errorf("códigos: %q", got)
	}
	if got := auditDetail([]byte(`{"invitación":true,"rol":"contributor"}`)); got != "con invitación · rol: Contribuidor" {
		t.Errorf("rol: %q", got)
	}
	got := auditDetail([]byte(`{"primero":true,"proveedor":"passkey","segundo_factor":false,"alcances":["a","b"]}`))
	want := "permisos: a, b · primera cuenta de la instalación · proveedor: passkey · segundo factor: no"
	if got != want {
		t.Errorf("detalle:\n%q\nse esperaba\n%q", got, want)
	}
}

func TestSesionesSoloDicenLasDireccionesQueHay(t *testing.T) {
	for _, c := range []struct{ first, last, want string }{
		{"", "", ""},
		{"", "10.0.0.2", "Último uso desde la IP 10.0.0.2"},
		{"10.0.0.1", "", "IP 10.0.0.1"},
		{"10.0.0.1", "10.0.0.1", "IP 10.0.0.1"},
		{"10.0.0.1", "10.0.0.2", "Entró desde la IP 10.0.0.1 · último uso desde 10.0.0.2"},
	} {
		if got := vcuentas.SessionIPs(c.first, c.last); got != c.want {
			t.Errorf("sessionIPs(%q, %q) = %q, se esperaba %q", c.first, c.last, got, c.want)
		}
	}
}
