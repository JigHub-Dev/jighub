package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"jighub/internal/store"
)

// «Nuevo plan»: la vista previa no crea nada, los errores salen con su línea y crear pide lo mismo que la API.
func TestPlanDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const path = "/equipo/jig/issues/plan"
	count := func(table string) (n int) {
		t.Helper()
		if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect(t, e.get(t, "/equipo/jig/issues"), http.StatusOK, `href="`+path+`"`)
	expect(t, e.get(t, path), http.StatusOK, "Nuevo plan", `name="tareas"`, `name="cola"`, `value="crear"`)
	before := count("issues")

	form := url.Values{"titulo": {"Exportar a PDF"}, "cola": {"si"}, "accion": {"ver"},
		"tareas": {"[api] Generar el PDF | carpetas: internal/pdf | talla: mediana\nPoner el botón | tras: api"}}
	expect(t, e.post(t, path, form, nil), http.StatusOK, "Vista previa", "Generar el PDF", "Poner el botón", "talla mediana", "en la cola de agentes")

	bad := url.Values{"titulo": {"Exportar"}, "accion": {"crear"},
		"tareas": {"[a] Uno | tras: b\n[b] Dos | tras: a\nTres | etiquetas: no-existe\nCuatro | prioridad: alta"}}
	expect(t, e.post(t, path, bad, nil), http.StatusUnprocessableEntity, "ciclo", "Línea 3: no hay ninguna etiqueta", "Línea 4: prioridad solo vale")
	if n := count("issues"); n != before {
		t.Fatalf("la vista previa o un plan malo crearon issues: %d", n-before)
	}

	form.Set("accion", "crear")
	w := e.post(t, path, form, nil)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/equipo/jig/issues/") {
		t.Fatalf("crear: %d %s", w.Code, body(w))
	}
	if n, q := count("issues")-before, count("issue_queue"); n != 3 || q != 2 {
		t.Fatalf("creados %d, en la cola %d", n, q)
	}

	// Sin gestionar issues no hay formulario ni se crea nada.
	bea, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, bea.ID)
	e.sessionFor(t, bea.ID)
	expect(t, e.get(t, path), http.StatusSeeOther)
	expect(t, e.post(t, path, form, nil), http.StatusSeeOther)
	if n := count("issues") - before; n != 3 {
		t.Fatalf("sin permiso se creó algo: %d", n)
	}
}

// Un doble clic (dos envíos iguales, a la vez o seguidos) crea el plan una sola vez; cambiar algo y volver a enviar crea otro.
func TestPlanDesdeLaWebNoSeCreaDosVeces(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const path = "/equipo/jig/issues/plan"
	count := func() (n int) {
		t.Helper()
		if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM issues`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	key := regexp.MustCompile(`name="envio" value="([^"]+)"`).FindStringSubmatch(expect(t, e.get(t, path), http.StatusOK))
	if key == nil {
		t.Fatal("el formulario no lleva «envio»")
	}
	before := count()
	form := url.Values{"envio": {key[1]}, "titulo": {"Exportar a PDF"}, "tareas": {"Generar el PDF"}, "accion": {"crear"}}

	var got [2]*httptest.ResponseRecorder
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = e.post(t, path, form, nil)
		}()
	}
	wg.Wait()
	want := got[0].Header().Get("Location")
	for _, w := range []*httptest.ResponseRecorder{got[0], got[1], e.post(t, path, form, nil)} {
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != want || !strings.HasPrefix(want, "/equipo/jig/issues/") {
			t.Fatalf("envío repetido: %d %q (antes %q) %s", w.Code, w.Header().Get("Location"), want, body(w))
		}
	}
	if n := count() - before; n != 2 {
		t.Fatalf("se crearon %d issues, no el padre y su tarea", n)
	}

	form.Set("titulo", "Exportar a CSV")
	if w := e.post(t, path, form, nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") == want {
		t.Fatalf("otro plan: %d %q", w.Code, w.Header().Get("Location"))
	}
	if n := count() - before; n != 4 {
		t.Fatalf("tras cambiar el título hay %d issues nuevos", n)
	}
}

// «Partir en tareas»: desde la ficha de un issue abierto, las tareas cuelgan de él y no se crea otro padre.
func TestPartirEnTareasDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	count := func() (n int) {
		t.Helper()
		if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM issues`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	made := e.post(t, "/equipo/jig/issues/plan", url.Values{"titulo": {"Exportar"}, "accion": {"crear"}, "tareas": {"Uno"}}, nil)
	issue := made.Header().Get("Location")
	if made.Code != http.StatusSeeOther || issue == "" {
		t.Fatalf("crear: %d %s", made.Code, body(made))
	}
	before := count()
	path := issue + "/plan"
	expect(t, e.get(t, issue), http.StatusOK, `href="`+path+`"`)
	if out := expect(t, e.get(t, path), http.StatusOK, "Partir en tareas", `name="tareas"`); strings.Contains(out, `name="titulo"`) {
		t.Error("pide el título de un issue que ya lo tiene")
	}
	cycle := url.Values{"accion": {"crear"}, "tareas": {"[a] Dos | tras: b\n[b] Tres | tras: a"}}
	expect(t, e.post(t, path, cycle, nil), http.StatusUnprocessableEntity, "ciclo")
	w := e.post(t, path, url.Values{"accion": {"crear"}, "tareas": {"Dos\nTres"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != issue {
		t.Fatalf("partir: %d %s", w.Code, body(w))
	}
	if n := count() - before; n != 2 {
		t.Fatalf("creados %d", n)
	}
}
