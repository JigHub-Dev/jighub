package web_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// «Añadir aquí» desde una columna y el límite por columna: issue y borrador, permisos, proyecto archivado y aviso.
func TestBoardColumnsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	e.get(t, "/equipo/jig/tronco")
	const base = "/equipo/tableros/1"
	if w := e.post(t, "/equipo/tableros", url.Values{"titulo": {"Columnas"}, "visibilidad": {"internal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	views := viewTabs(body(e.get(t, base)))
	if len(views) != 2 {
		t.Fatalf("vistas: %v", views)
	}
	cards := base + "?v=" + views[1][1]
	page := func() string { return html.UnescapeString(body(e.get(t, cards))) }

	// Un tablero vacío ya enseña sus columnas, con el formulario y los proyectos donde se puede abrir.
	p := page()
	opt := regexp.MustCompile(`"id":"([0-9a-f-]{36})","titulo":"En curso"`).FindStringSubmatch(p)
	field := regexp.MustCompile(`"grupo":"([0-9a-f-]{36})"`).FindStringSubmatch(p)
	if opt == nil || field == nil || !strings.Contains(p, `"nuevo":{"accion":"`+base+`/columna"`) || !strings.Contains(p, `"proyectos":["jig"`) {
		t.Fatalf("columnas: %s", p[:min(len(p), 800)])
	}
	add := func(title, project string) url.Values {
		return url.Values{"campo": {field[1]}, "columna": {opt[1]}, "titulo": {title}, "proyecto": {project}, "volver": {cards}}
	}
	if w := e.post(t, base+"/columna", add("Arreglar el diff", "jig"), nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != cards {
		t.Fatalf("issue: %d %s", w.Code, w.Header().Get("Location"))
	}
	if b := body(e.get(t, "/equipo/jig/issues/1")); !strings.Contains(b, "Arreglar el diff") {
		t.Fatal("el issue se abrió en el proyecto")
	}
	if w := e.post(t, base+"/columna", add("Una idea", ""), nil); w.Code != http.StatusSeeOther {
		t.Fatalf("borrador: %d", w.Code)
	}
	if n := strings.Count(page(), `"col":"`+opt[1]+`"`); n != 2 {
		t.Fatalf("las dos nacen en la columna: %d", n)
	}

	// El límite avisa, cuenta lo que el filtro no enseña y no bloquea.
	if w := e.post(t, base+"/campos/"+field[1]+"/limites", url.Values{"limite_" + opt[1]: {"1"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("límite: %d", w.Code)
	}
	if p := page(); !strings.Contains(p, `"limite":1`) {
		t.Fatalf("la columna trae su límite: %s", p[:min(len(p), 800)])
	}
	filtered := html.UnescapeString(body(e.get(t, cards+"&f=1&q=is%3Aborrador")))
	if !strings.Contains(filtered, `"fuera":1`) {
		t.Fatalf("lo filtrado cuenta para el límite: %s", filtered[:min(len(filtered), 800)])
	}
	if !strings.Contains(body(e.get(t, base+"/ajustes")), `name="limite_`+opt[1]+`"`) {
		t.Fatal("los ajustes dejan cambiar el límite")
	}

	// Un proyecto que no existe o no se lee responde lo mismo, sin abrir nada.
	e.post(t, base+"/columna", add("Nada", "noexiste"), nil)
	if strings.Contains(page(), `"titulo":"Nada"`) {
		t.Fatal("con un proyecto desconocido no se crea nada, tampoco un borrador")
	}

	// Un proyecto archivado no se ofrece ni admite issues.
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	old, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "viejo", Name: "viejo", JigdProject: "viejo", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET archived_at = now() WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	// Solo la lista de dónde abrir: «añadir por búsqueda» sí lo ofrece, que de un archivado se puede leer.
	if !strings.Contains(page(), `"proyectos":["jig"]`) {
		t.Fatal("un archivado no se ofrece")
	}
	e.post(t, base+"/columna", add("En el archivado", "viejo"), nil)
	var n int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM issues WHERE project_id = $1`, old.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("issues en el archivado: %d %v", n, err)
	}

	// Con los issues apagados tampoco se ofrece ni se abre.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET archived_at = NULL, issues_off = true WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page(), `"viejo"`) {
		t.Fatal("con los issues apagados no se ofrece")
	}
	e.post(t, base+"/columna", add("Con issues apagados", "viejo"), nil)
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM issues WHERE project_id = $1`, old.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("issues en un proyecto sin issues: %d %v", n, err)
	}

	// Sin sesión no se crea nada.
	e.cookie = nil
	if w := e.post(t, base+"/columna", add("Anónimo", "jig"), nil); w.Code == http.StatusOK {
		t.Fatalf("anónimo: %d", w.Code)
	}
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*) FROM issues WHERE title = 'Anónimo'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("anónimo creó un issue: %d %v", n, err)
	}
}

// Convertir un borrador pide lo mismo que abrir en una columna: aquí, la plantilla obligatoria.
func TestConvertirBorradorComoEnLaColumna(t *testing.T) {
	e := newEnv(t)
	setFakeTemplates(t, map[string]string{
		"vieja.md":   "---\nname: Vieja\nabout: Plantilla\n---\n## Pasos\n",
		"config.yml": "blank_issues_enabled: false\n",
	})
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.cpost(t, "/equipo/tableros", url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}})
	e.cpost(t, "/equipo/tableros/1/items", url.Values{"borrador": {"Pendiente"}})
	var item string
	if err := e.pl.QueryRow(t.Context(), `SELECT id::text FROM board_items`).Scan(&item); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/equipo/tableros/1/items/"+item+"/convertir", url.Values{"proyecto": {"jig"}})
	var n int
	if err := e.pl.QueryRow(t.Context(), `SELECT count(*) FROM issues`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("el proyecto pide plantilla y se abrieron %d issues", n)
	}
}
