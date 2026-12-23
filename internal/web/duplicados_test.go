package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Al escribir el título se ofrecen los issues parecidos, y lo que no se parece no sale.
func TestParecidosAlAbrirIssue(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"El inicio de sesión falla en el móvil"}, "body": {"Detalle."}}), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/issues/parecidos?titulo="+url.QueryEscape("Falla iniciar sesión en móvil")), 200, "El inicio de sesión falla en el móvil", `href="/equipo/jig/issues/1"`)
	if b := expect(t, e.get(t, "/equipo/jig/issues/parecidos?titulo=Exportar+a+PDF"), 200); strings.Contains(b, "móvil") {
		t.Errorf("no se parece: %s", b)
	}
}
