package web_test

import (
	"context"
	"net/url"
	"regexp"
	"testing"

	"jighub/internal/store"
)

// Ajustes → Automatizaciones: enseña a qué afecta antes de guardar, crea, pausa y borra; sin el permiso no se hace nada.
func TestAutomatizacionesEnAjustes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig/ajustes/automatizaciones"
	expect(t, e.get(t, base), 200, "Todavía no hay reglas", "Avisar de lo parado", "Todavía nada")
	expect(t, e.get(t, base+"?nueva=asignar"), 200, "Cuando le pongan la etiqueta", "Ver a qué afectaría")
	expect(t, e.get(t, base+"?nueva=archivar"), 200, "no tiene tableros abiertos")
	expect(t, e.get(t, base+"?nueva=avisar&ver=1&dias=0"), 200, "Los días van de 1 a 365.")
	expect(t, e.get(t, base+"?nueva=avisar&ver=1&dias=7"), 200, "Parados hoy", "Crear regla")

	rule := url.Values{"nueva": {"avisar"}, "dias": {"7"}}
	expect(t, e.postForm(t, base, rule), 303)
	b := expect(t, e.get(t, base), 200, "Cuando un issue abierto lleva 7 días sin actividad", "Activa", "Actúa con los permisos de @ana")
	m := regexp.MustCompile(`automatizaciones/([0-9a-f-]{36})/pausar`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("la regla no ofrece pausarla")
	}
	expect(t, e.postForm(t, base+"/"+m[1]+"/pausar", nil), 303)
	expect(t, e.get(t, base), 200, "Pausada", "Encender")

	beto, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	e.sessionFor(t, beto.ID)
	if w := e.get(t, base); w.Code == 200 {
		t.Fatal("sin rol no se ven las reglas")
	}
	e.postForm(t, base+"/"+m[1]+"/borrar", nil)
	e.postForm(t, base, rule)
	e.cookie = ana
	b = expect(t, e.get(t, base), 200, "Pausada")
	if n := len(regexp.MustCompile(`/borrar"`).FindAllString(b, -1)); n != 1 {
		t.Fatalf("sin rol no se crea ni se borra: %d reglas", n)
	}

	expect(t, e.postForm(t, base+"/"+m[1]+"/borrar", nil), 303)
	expect(t, e.get(t, base), 200, "Todavía no hay reglas")
}
