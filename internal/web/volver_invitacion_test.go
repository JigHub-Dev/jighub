package web

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/web/vistas/vbase"
)

// Una entrada que no sale vuelve a la invitación desde la que se empezó; con cualquier otra cosa, a «Entrar».
func TestEntradaFallidaVuelveALaInvitacion(t *testing.T) {
	for back, want := range map[string]string{
		"":                          "/entrar",
		"/invitacion/jh_inv_abc":    "/invitacion/jh_inv_abc",
		"/equipo/jig":               "/entrar",
		"//otro.sitio/invitacion/x": "/entrar",
	} {
		r := httptest.NewRequest(http.MethodGet, "/entrar/github/retorno", nil)
		if back != "" {
			r.AddCookie(&http.Cookie{Name: vbase.ReturnCookie, Value: base64.RawURLEncoding.EncodeToString([]byte(back))})
		}
		if got := entryPage(r); got != want {
			t.Errorf("entryPage(%q) = %q, quiero %q", back, got, want)
		}
	}
}
