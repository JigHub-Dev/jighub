package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestTokenPrecargadoPorLaURL(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.get(t, "/ajustes/tokens?nombre=Propuestas+a+equipo/jig&permiso=project.read&permiso=project.propose&permiso=org.members.manage&proyecto=equipo/jig")
	b := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("tokens: %d", w.Code)
	}
	for _, want := range []string{`value="Propuestas a equipo/jig"`} {
		if !strings.Contains(b, want) {
			t.Fatalf("falta %q", want)
		}
	}
	checked := func(name, value string) bool {
		re := regexp.MustCompile(`<input[^>]*name="` + name + `"[^>]*value="` + regexp.QuoteMeta(value) + `"[^>]*>`)
		m := re.FindString(b)
		return m != "" && strings.Contains(m, " checked")
	}
	if !checked("permiso", "project.read") || !checked("permiso", "project.propose") {
		t.Fatal("project.read y project.propose deberían venir marcados")
	}
	if checked("permiso", "project.land") || checked("permiso", "org.read") {
		t.Fatal("solo los pedidos deberían venir marcados")
	}
	if !strings.Contains(b, `value="algunos" checked`) {
		t.Fatal("el alcance debería venir en «algunos»")
	}
	org, _ := e.q.GetOrgBySlug(context.Background(), "equipo")
	proj, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if !checked("proyecto", proj.ID.String()) {
		t.Fatal("el proyecto pedido debería venir marcado")
	}
}

// touch registra en el índice de rutas que el tronco tiene estos archivos (así los encuentra la portada de comunidad).
func (e *env) touchPaths(t *testing.T, project string, paths ...string) {
	t.Helper()
	org, _ := e.q.GetOrgBySlug(context.Background(), "equipo")
	proj, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: org.ID, Slug: project})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES ($1, $2, 1, 'add', 10)`, proj.ID, p); err != nil {
			t.Fatal(err)
		}
	}
	// El índice de rutas queda al día en la punta del jigd de juguete (@3): si no, la siguiente página lo rehace desde jigd y
	// borra lo insertado. El índice del tronco (indexed_tip) se deja como esté.
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, 0, 3)
		ON CONFLICT (project_id) DO UPDATE SET touch_tip = 3`, proj.ID); err != nil {
		t.Fatal(err)
	}
}

func TestComoContribuirSinGuia(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")

	w := e.get(t, "/equipo/jig/contribuir")
	b := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("contribuir: %d %s", w.Code, b[:min(len(b), 300)])
	}
	for _, want := range []string{
		"Cómo contribuir a", "Eres miembro", "no publicó una guía de contribución",
		"Crear un token de propuesta", "/ajustes/tokens?nombre=Propuestas+a+equipo%2Fjig&amp;permiso=project.read&amp;permiso=project.propose&amp;proyecto=equipo%2Fjig",
		"http://localhost:8080/api/v1/projects/equipo/jig/proposals", "Authorization: Bearer $JIGHUB_TOKEN",
		"Cupos y agentes", "Primeras contribuciones", "Ahora no hay issues abiertos",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(b, "jh_pat_") {
		t.Error("la página no debe mostrar ningún token")
	}
	for _, p := range []string{"/equipo/jig/propuestas", "/equipo/jig/"} {
		if !strings.Contains(e.get(t, p).Body.String(), `href="/equipo/jig/contribuir"`) {
			t.Errorf("%s no enlaza «Cómo contribuir»", p)
		}
	}
	if b = e.get(t, "/equipo/jig/propuestas/nueva").Body.String(); strings.Contains(b, "Antes de proponer, lee la guía") || !strings.Contains(b, "Así se contribuye a este proyecto") {
		t.Error("sin guía el formulario solo apunta a «Cómo contribuir»")
	}
}

func TestComoContribuirConGuiaPlantillaEIssues(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{
		"CONTRIBUTING.md":      "# Antes de empezar\n\nCorre las pruebas con **make test**.\n",
		".jighub/PROPUESTA.md": "## Qué cambia\n\n## Cómo se probó\n",
	}
	lastJigd.mu.Unlock()
	e.touchPaths(t, "jig", "CONTRIBUTING.md", ".jighub/PROPUESTA.md")

	e.get(t, "/equipo/jig/etiquetas") // la organización recibe su juego de etiquetas la primera vez que se consultan
	var labelID string
	if err := e.pool(t).QueryRow(context.Background(), `SELECT id::text FROM labels WHERE name = 'buen primer cambio' LIMIT 1`).Scan(&labelID); err != nil {
		t.Fatalf("la etiqueta del juego por defecto: %v", err)
	}
	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Corregir el ejemplo del README"}, "body": {"Falta una coma."}, "etiqueta": {labelID}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("abrir issue: %d %s", w.Code, w.Body.String()[:min(w.Body.Len(), 300)])
	}
	if w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear propuesta: %d", w.Code)
	}

	b := e.get(t, "/equipo/jig/contribuir").Body.String()
	for _, want := range []string{"Léela antes de proponer", "CONTRIBUTING.md", "PROPUESTA.md", "Corregir el ejemplo del README", "/equipo/jig/issues/1"} {
		if !strings.Contains(b, want) {
			t.Errorf("contribuir: falta %q", want)
		}
	}

	b = e.get(t, "/equipo/jig/propuestas/nueva").Body.String()
	for _, want := range []string{"Antes de proponer, lee la guía de contribución", "<strong>make test</strong>", "## Qué cambia", "Viene de la plantilla del proyecto"} {
		if !strings.Contains(b, want) {
			t.Errorf("formulario: falta %q", want)
		}
	}
	// Un envío que falla no pierde la guía ni borra lo escrito.
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Mala"}, "descripcion": {"mi texto"}, "modo": {"archivo"}, "ruta": {"../x", "", ""}, "contenido": {"x", "", ""}})
	if b = w.Body.String(); w.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "Antes de proponer, lee la guía") || !strings.Contains(b, "mi texto") || strings.Contains(b, "## Qué cambia") {
		t.Errorf("el error conserva la guía y lo escrito, sin volver a pisarlo con la plantilla: %d", w.Code)
	}
	if b = e.get(t, "/equipo/jig/propuestas").Body.String(); !strings.Contains(b, "Léela antes de proponer") {
		t.Error("la lista de propuestas enlaza la guía")
	}
}

// Sin cuenta, la portada de un proyecto público ofrece «Derivar», en la cabecera y en la fila del móvil, y lleva a entrar y
// volver. Archivado no admite la copia: no se ofrece.
func TestSinCuentaDerivarLlevaAEntrarYVolver(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	publicJig(t, e)
	body := expect(t, e.anon(t, "/equipo/jig/"), http.StatusOK)
	for _, class := range []string{"cod-derivar", "cod-derivar-movil"} {
		link := regexp.MustCompile(`<a[^>]*\b` + class + `"[^>]*href="/entrar\?volver=%2Fequipo%2Fjig"`)
		if !link.MatchString(body) {
			t.Errorf("sin cuenta falta «Derivar» (%s) que lleve a entrar y volver", class)
		}
	}
	if !strings.Contains(expect(t, e.get(t, "/equipo/jig/"), http.StatusOK), `href="/equipo/jig/derivar"`) {
		t.Error("con cuenta falta «Derivar»")
	}
	e.sql(t, `UPDATE projects SET archived_at = now() WHERE slug = 'jig'`)
	if strings.Contains(expect(t, e.anon(t, "/equipo/jig/"), http.StatusOK), "cod-derivar") {
		t.Error("archivado: no se puede derivar y se ofrece")
	}
	for _, path := range []string{"/equipo/jig/", "/equipo/jig/comunidad", "/equipo/jig/derivados"} {
		if b := expect(t, e.get(t, path), http.StatusOK); strings.Contains(b, `href="/equipo/jig/derivar"`) {
			t.Errorf("%s con cuenta: archivado no admite la copia y se ofrece", path)
		}
	}
	expect(t, e.cpost(t, "/equipo/jig/derivar", url.Values{"org": {"equipo"}, "nombre": {"copia"}}), http.StatusForbidden)
}
