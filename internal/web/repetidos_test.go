package web_test

import (
	"context"
	"net/url"
	"regexp"
	"testing"

	"jighub/internal/store"
)

// Ajustes → Issues que se repiten: se crea, se ve la próxima fecha, se pausa y se borra; sin el permiso no se hace nada.
func TestIssuesRepetidosEnAjustes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig/ajustes/issues-repetidos"
	expect(t, e.get(t, base), 200, "Todavía no se repite ninguno", "Hora (UTC)")
	expect(t, e.get(t, "/equipo/jig/ajustes/automatizaciones"), 200, base)

	form := url.Values{"titulo": {"revisar dependencias"}, "texto": {"la lista"}, "cada": {"mes"}, "dia_mes": {"40"}, "dia_semana": {"1"}, "hora": {"9"}}
	// Lo que no vale vuelve con lo escrito.
	expect(t, e.postForm(t, base, form), 422, "La frecuencia es cada semana", "revisar dependencias", "la lista")
	form.Set("dia_mes", "31")
	expect(t, e.postForm(t, base, form), 303)
	b := expect(t, e.get(t, base), 200, "revisar dependencias", "El día 31 de cada mes a las 09:00 UTC", "Próximo:", "Lo abre @ana")
	m := regexp.MustCompile(`issues-repetidos/([0-9a-f-]{36})/pausar`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("no ofrece pausarlo")
	}
	expect(t, e.postForm(t, base+"/"+m[1]+"/pausar", nil), 303)
	expect(t, e.get(t, base), 200, "Pausado", "Encender")

	beto, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	e.sessionFor(t, beto.ID)
	if w := e.get(t, base); w.Code == 200 {
		t.Fatal("sin rol no se ven")
	}
	e.postForm(t, base+"/"+m[1]+"/borrar", nil)
	e.postForm(t, base, form)
	e.cookie = ana
	b = expect(t, e.get(t, base), 200, "Pausado")
	if n := len(regexp.MustCompile(`/borrar"`).FindAllString(b, -1)); n != 1 {
		t.Fatalf("sin rol no se crea ni se borra: %d", n)
	}

	expect(t, e.postForm(t, base+"/"+m[1]+"/borrar", nil), 303)
	expect(t, e.get(t, base), 200, "Todavía no se repite ninguno")
}
