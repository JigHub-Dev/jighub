package web_test

import (
	"context"
	"net/url"
	"regexp"
	"strings"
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

// El formulario ofrece los disparadores «se abre» y «se arregla» y la acción «etiquetar», y guarda lo elegido.
func TestAutomatizacionesFormularioEtiquetar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig/ajustes/automatizaciones"
	expect(t, e.get(t, "/equipo/jig/etiquetas"), 200) // siembra las etiquetas de fábrica
	b := expect(t, e.get(t, base+"?nueva=etiquetar"), 200, "Cuando un issue", "Se abre", "Entra un cambio que lo arregla", "Ponerle la etiqueta")
	m := regexp.MustCompile(`(?s)id="au-poner".*?<option value="([^"]+)"`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("no ofrece etiquetas que poner")
	}
	rule := url.Values{"nueva": {"etiquetar"}, "cuando": {"opened"}, "poner": {m[1]}}
	expect(t, e.get(t, base+"?ver=1&"+rule.Encode()), 200, "Abiertos en los últimos 30 días", "Crear regla")
	expect(t, e.postForm(t, base, rule), 303)
	expect(t, e.get(t, base), 200, "Cuando se abre un issue", "Ponerle la etiqueta «")
}

// «Dar a los agentes» y «Poner plazo» eligen etiqueta como las demás, y la vista previa de «Soltar lo parado» no habla de avisos.
func TestAutomatizacionesFormularioColaPlazoYSoltar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig/ajustes/automatizaciones"
	expect(t, e.get(t, "/equipo/jig/etiquetas"), 200) // siembra las etiquetas de fábrica
	for _, x := range []struct {
		kind, list, saved string
		extra             url.Values
	}{
		{"encolar", "au-cola-etiqueta", "Ponerlo en la cola de agentes con prioridad alta", url.Values{"prioridad": {"alta"}}},
		{"plazo", "au-plazo-etiqueta", "Ponerle fecha límite a 3 días, si no tiene", url.Values{"dias": {"3"}, "cuando": {"labeled"}}},
	} {
		b := expect(t, e.get(t, base+"?nueva="+x.kind), 200, "Cuando le pongan la etiqueta", "Ver a qué afectaría")
		m := regexp.MustCompile(`(?s)id="` + x.list + `".*?<option value="([^"]+)"`).FindStringSubmatch(b)
		if m == nil {
			t.Fatalf("%s no ofrece etiquetas", x.kind)
		}
		rule := url.Values{"nueva": {x.kind}, "etiqueta": {m[1]}}
		for k, v := range x.extra {
			rule[k] = v
		}
		expect(t, e.get(t, base+"?ver=1&"+rule.Encode()), 200, "Crear regla")
		expect(t, e.postForm(t, base, rule), 303)
		expect(t, e.get(t, base), 200, x.saved)
	}
	b := expect(t, e.get(t, base+"?nueva=soltar&ver=1&dias=7"), 200, "Parados hoy con un agente asignado", "Crear regla")
	if strings.Contains(b, "Al guardarla avisará") {
		t.Fatal("la vista previa de soltar habla de avisar")
	}
	expect(t, e.postForm(t, base, url.Values{"nueva": {"soltar"}, "dias": {"7"}}), 303)
	expect(t, e.get(t, base), 200, "Quitar a los agentes asignados.")
}
