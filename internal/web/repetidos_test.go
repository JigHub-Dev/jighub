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
	expect(t, e.postForm(t, base, form), 422, "La frecuencia es cada día", "revisar dependencias", "la lista")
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

// Trabajo programado: se ve la última y la próxima vez, y una persona puede lanzarlo ya.
func TestTrabajoProgramadoSeVeYSeLanza(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig/programado"
	expect(t, e.get(t, base), 200, "No hay nada programado")
	form := url.Values{"titulo": {"repasar pruebas"}, "cada": {"dia"}, "dia_semana": {"1"}, "dia_mes": {"1"}, "hora": {"3"}, "cola": {"1"}}
	expect(t, e.postForm(t, "/equipo/jig/ajustes/issues-repetidos", form), 303)
	b := expect(t, e.get(t, base), 200, "repasar pruebas", "Un issue, a la cola de agentes", "Cada día a las 03:00 UTC")
	m := regexp.MustCompile(`programado/([0-9a-f-]{36})/lanzar`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("no ofrece lanzarlo")
	}
	w := e.postForm(t, base+"/"+m[1]+"/lanzar", nil)
	expect(t, w, 303)
	expect(t, e.follow(t, w, base), 200, "Creado el #1.", "#1") // el aviso viaja en una cookie
}

// Editar sin borrar: el formulario vuelve relleno y lo cambiado se ve en la lista.
func TestEditarUnIssueRepetidoEnAjustes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/jig/ajustes/issues-repetidos"
	form := url.Values{"titulo": {"revisar dependencias"}, "texto": {"la lista"}, "cada": {"semana"}, "dia_semana": {"1", "4"}, "hora": {"9"}}
	expect(t, e.postForm(t, base, form), 303)
	b := expect(t, e.get(t, base), 200, "Cada lunes y jueves a las 09:00 UTC")
	m := regexp.MustCompile(`issues-repetidos/([0-9a-f-]{36})/editar`).FindStringSubmatch(b)
	if m == nil {
		t.Fatal("no ofrece editarlo")
	}
	expect(t, e.get(t, base+"/"+m[1]+"/editar"), 200, "revisar dependencias", "la lista", "Cancelar")
	form = url.Values{"titulo": {"revisar a fondo"}, "texto": {"la lista"}, "cada": {"quincena"}, "dia_semana": {"5"}, "hora": {"7"}}
	expect(t, e.postForm(t, base+"/"+m[1]+"/editar", form), 303)
	b = expect(t, e.get(t, base), 200, "revisar a fondo", "Cada dos semanas, viernes a las 07:00 UTC")
	if n := len(regexp.MustCompile(`/borrar"`).FindAllString(b, -1)); n != 1 {
		t.Fatalf("editar no crea otra: %d", n)
	}
}
