package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestParaEmpezarPorEtiquetaYLenguaje(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seedExplore(t, e)
	seedFacets(t, e)
	e.login(t)
	e.get(t, "/equipo/jig/etiquetas") // la organización recibe su juego de etiquetas la primera vez que se consultan
	label := func(name string) string {
		var id string
		if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM labels WHERE name = $1 AND project_id IS NULL LIMIT 1`, name).Scan(&id); err != nil {
			t.Fatalf("la etiqueta %q del juego por defecto: %v", name, err)
		}
		return id
	}
	humans, agents := label("buen primer cambio"), label("apto para agentes")
	open := func(project, title, labelID string) {
		t.Helper()
		if w := e.post(t, "/equipo/"+project+"/issues", url.Values{"titulo": {title}, "body": {"Detalle."}, "etiqueta": {labelID}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir issue en %s: %d %.300s", project, w.Code, w.Body.String())
		}
	}
	open("jig", "Corregir una tilde", humans)         // #1
	open("jig", "Ya tiene responsable", humans)       // #2
	open("jig", "La propuesta lo cierra", humans)     // #3
	open("jig", "Renombrar una funcion", agents)      // #4
	open("otro", "Documentar la bandera", humans)     // otro#1
	open("sinlistar", "No sale en Explorar", humans)  // proyecto sin listar
	open("oculto", "Reservado de un privado", humans) // proyecto privado
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO issue_assignees (issue_id, name, kind, assigned_by) SELECT id, 'ana', 'person', 'ana' FROM issues WHERE title = 'Ya tiene responsable'`); err != nil {
		t.Fatal(err)
	}
	if w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Arreglo"}, "descripcion": {"Cierra #3."}, "modo": {"archivo"}, "ruta": {"docs/a.md", "", ""}, "contenido": {"a\n", "", ""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear propuesta: %d", w.Code)
	}

	anon := &env{h: e.h, q: e.q}
	b := expect(t, anon.get(t, "/para-empezar"), 200, "Para empezar", "Para agentes", "Corregir una tilde", "Documentar la bandera",
		`href="/equipo/jig/issues/1"`, "equipo/jig", `href="/para-empezar?lenguaje=Go"`, `href="/para-empezar?lenguaje=Rust"`)
	for _, hidden := range []string{"Ya tiene responsable", "La propuesta lo cierra", "Renombrar una funcion", "No sale en Explorar", "Reservado de un privado"} {
		if strings.Contains(b, hidden) {
			t.Errorf("no debería salir %q", hidden)
		}
	}
	b = expect(t, anon.get(t, "/para-empezar?para=agentes"), 200, "Renombrar una funcion", "apto para agentes")
	if strings.Contains(b, "Corregir una tilde") {
		t.Error("la pestaña de agentes solo trae la etiqueta de agentes")
	}
	b = expect(t, anon.get(t, "/para-empezar?lenguaje=Rust"), 200, "Documentar la bandera", `aria-current="true"`, `content="noindex"`)
	if strings.Contains(b, "Corregir una tilde") {
		t.Error("el filtro de lenguaje deja fuera los demás proyectos")
	}
	expect(t, anon.get(t, "/para-empezar?lenguaje=COBOL"), 200, "Ninguna issue en COBOL")
	// De una organización: las mismas, y los enlaces no se salen de ella.
	expect(t, anon.get(t, "/para-empezar?organizacion=equipo"), 200, "Corregir una tilde", `href="/para-empezar?lenguaje=Go&amp;organizacion=equipo"`)
	expect(t, anon.get(t, "/para-empezar?organizacion=no-existe"), 404)

	// Bloqueado en el proyecto: lo que esa cuenta abrió deja de ofrecerse allí.
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO project_blocks (project_id, user_id) SELECT p.id, u.id FROM projects p, users u WHERE p.slug = 'otro' AND u.handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(anon.get(t, "/para-empezar").Body.String(), "Documentar la bandera") {
		t.Error("las issues de una cuenta bloqueada en el proyecto no salen")
	}
	// Un proyecto que deja de ser público deja de salir en la petición siguiente.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(anon.get(t, "/para-empezar").Body.String(), "Corregir una tilde") {
		t.Error("lo de un proyecto que ya no es público no sale")
	}
}

// Una página más allá de la última no dice que no hay issues: dice que no hay más y enlaza a la primera con los mismos filtros.
func TestParaEmpezarPaginaPasada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	seedExplore(t, e)
	seedFacets(t, e)
	e.login(t)
	e.get(t, "/equipo/jig/etiquetas")
	var label string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM labels WHERE name = 'buen primer cambio' AND project_id IS NULL LIMIT 1`).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Corregir una tilde"}, "body": {"Detalle."}, "etiqueta": {label}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir issue: %d", w.Code)
	}
	anon := &env{h: e.h, q: e.q}
	for path, first := range map[string]string{
		"/para-empezar?pagina=2":             `href="/para-empezar"`,
		"/para-empezar?lenguaje=Go&pagina=9": `href="/para-empezar?lenguaje=Go"`,
	} {
		if b := expect(t, anon.get(t, path), 200, "No hay más issues", "Ir a la primera página", first, `content="noindex"`); strings.Contains(b, "No hay issues con") {
			t.Errorf("%s: dice que no hay issues aunque las hay", path)
		}
	}
	// Sin ninguna issue en la pestaña, el mensaje de siempre.
	expect(t, anon.get(t, "/para-empezar?para=agentes&pagina=2"), 200, "No hay issues con")
}

func seedFacets(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	for _, f := range []struct{ slug, license string }{{"jig", "MIT"}, {"otro", "otra"}} {
		langs := "'{Go,TypeScript}'"
		if f.slug == "otro" {
			langs = "'{Rust}'"
		}
		if _, err := e.pool(t).Exec(ctx, `INSERT INTO project_facets (project_id, tip, languages, license) SELECT id, 1, `+langs+`, $2 FROM projects WHERE slug = $1`, f.slug, f.license); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParaEmpezarPestanaConservaLenguaje(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/para-empezar?lenguaje=Go"), 200, `href="/para-empezar?lenguaje=Go&amp;para=agentes"`)
}
