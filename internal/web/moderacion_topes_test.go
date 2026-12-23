package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Sin topes nada cambia; con uno, quien no es del proyecto abre hasta ahí (discusiones y issues) y al cerrar vuelve a caber.
// Quien tiene un rol no tiene tope, y ni un agente con rol de dueño ni alguien de fuera los pone.
func TestTopesDeAbiertos(t *testing.T) {
	m := newModEnv(t)
	to := "/equipo/jig/moderacion/topes"
	caps := url.Values{"issues": {"1"}, "discusiones": {"1"}, "propuestas": {""}}

	expect(t, m.other.cpost(t, to, caps), http.StatusForbidden)
	expect(t, m.agent.cpost(t, to, caps), http.StatusForbidden)
	expect(t, m.owner.cpost(t, to, caps), http.StatusSeeOther)

	talk := func(title string) url.Values {
		return url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"cuerpo"}}
	}
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", talk("La primera")), http.StatusSeeOther)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", talk("La segunda")), http.StatusUnprocessableEntity, "a quien no es del proyecto")
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones", talk("De quien mantiene")), http.StatusSeeOther)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones", talk("Otra de quien mantiene")), http.StatusSeeOther)

	issue := func(who *env, title string, code int, has ...string) {
		t.Helper()
		expect(t, who.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {title}, "body": {"cuerpo"}}), code, has...)
	}
	issue(m.other, "uno", http.StatusSeeOther)
	issue(m.other, "dos", http.StatusConflict, "Llegaste al tope de abiertos")
	// Cerrado el primero vuelve a caber, y reabrirlo con el sitio ocupado no se deja.
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"cerrar"}}), http.StatusSeeOther)
	issue(m.other, "dos", http.StatusSeeOther)
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"reabrir"}}), http.StatusConflict, "Llegaste al tope de abiertos")

	// Vaciar el formulario quita los topes.
	expect(t, m.owner.cpost(t, to, url.Values{}), http.StatusSeeOther)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", talk("La segunda")), http.StatusSeeOther)
}
