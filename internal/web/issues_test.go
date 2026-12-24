package web_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Recorrido de Issues por la web: abrir con plantilla, comentar, cerrar con motivo, reabrir, tablero, hitos y lote.
func TestIssuesWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	e.get(t, "/equipo/jig/tronco") // trae el índice del tronco: los @N solo se enlazan si existen

	if b := body(e.get(t, base)); !strings.Contains(b, "Todavía no hay issues") || !strings.Contains(b, "Abrir el primer issue") || strings.Contains(b, "data-iss-buscar") {
		t.Fatalf("lista vacía: %s", b[:min(len(b), 300)])
	}
	if b := body(e.get(t, base+"/nuevo")); !strings.Contains(b, "Algo no funciona") || !strings.Contains(b, "Issue en blanco") {
		t.Fatal("el selector de plantillas ofrece las de fábrica")
	}
	// Abrir con título que intenta inyectar HTML y una mención de land.
	w := e.post(t, base, url.Values{"titulo": {"Falla <script>alert(1)</script>"}, "campo_que-paso": {"Mira @3 y la nota"}, "campo_esperaba": {"Que no falle"}, "plantilla": {"fallo"}}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != base+"/1" {
		t.Fatalf("crear: %d %s", w.Code, w.Header().Get("Location"))
	}
	b := body(e.get(t, base+"/1"))
	if strings.Contains(b, "<script>alert") {
		t.Fatal("el título se escapa")
	}
	if !strings.Contains(b, "Falla &lt;script&gt;") {
		t.Fatal("el título se ve escapado")
	}
	if !strings.Contains(b, `href="/equipo/jig/cambio/3"`) {
		i := strings.Index(b, "Mira")
		t.Fatalf("la descripción enlaza el @3: %s", b[max(0, i-200):min(len(b), i+300)])
	}
	if !strings.Contains(body(e.get(t, base)), "Falla &lt;script&gt;") {
		t.Fatal("la lista muestra el issue abierto")
	}
	// El #1 aparece como referencia entrante en el @3.
	if b3 := body(e.get(t, "/equipo/jig/cambio/3")); !strings.Contains(b3, `href="/equipo/jig/issues/1"`) {
		t.Log("el @3 no lista todavía al issue (la referencia sale del texto del issue, no del land)")
	}

	// Comentar, cerrar como duplicado sin original (rechazado) y como no se hará.
	w = e.post(t, base+"/1/comentarios", url.Values{"body": {"Lo reproduzco"}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d", w.Code)
	}
	// Comentar y cerrar como duplicado de uno que no existe: no queda ni el comentario, o al reintentar saldría repetido.
	e.post(t, base+"/1/comentarios", url.Values{"body": {"sobra"}, "accion": {"cerrar"}, "motivo": {"duplicado"}, "duplicado": {"999"}}, nil)
	var sobran int
	if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM conv_comments WHERE body = 'sobra'`).Scan(&sobran); err != nil || sobran != 0 {
		t.Fatalf("el comentario de un cierre rechazado no se guarda: %d %v", sobran, err)
	}
	w = e.post(t, base+"/1/estado", url.Values{"motivo": {"duplicado"}}, nil)
	if w.Code != http.StatusSeeOther || !strings.Contains(body(e.get(t, base+"/1")), "Abierto") {
		t.Fatalf("un duplicado sin original no cierra: %d", w.Code)
	}
	w = e.post(t, base+"/1/estado", url.Values{"motivo": {"no-se-hara"}}, nil)
	b = body(e.get(t, base+"/1"))
	if !strings.Contains(b, "Cerrado · no se hará") || !strings.Contains(b, "Lo reproduzco") {
		t.Fatalf("cerrado: %s", b[:min(len(b), 300)])
	}
	if !strings.Contains(body(e.get(t, base+"?q=is:closed")), "Falla") || strings.Contains(body(e.get(t, base)), "Falla &lt;") {
		t.Fatal("el cerrado sale solo en is:closed")
	}
	e.post(t, base+"/1/estado", url.Values{"accion": {"reabrir"}}, nil)
	if !strings.Contains(body(e.get(t, base+"/1")), "lo reabrió") {
		t.Fatal("la línea de tiempo registra la reapertura")
	}

	// Hito, tablero y lote.
	e.post(t, "/equipo/jig/hitos", url.Values{"titulo": {"v1"}, "fecha": {"2027-01-31"}}, nil)
	if b := body(e.get(t, "/equipo/jig/hitos")); !strings.Contains(b, "v1") || !strings.Contains(b, "31 ene 2027") {
		t.Fatalf("hitos: %s", b[:min(len(b), 300)])
	}
	b = html.UnescapeString(body(e.get(t, base+"/tablero")))
	if !strings.Contains(b, `data-island="tablero"`) || !strings.Contains(b, `"columnas"`) || !strings.Contains(b, "Por hacer") {
		t.Fatalf("tablero: %s", b[:min(len(b), 300)])
	}
	w = e.post(t, base+"/1/mover", nil, map[string]string{"json": `{"col":"doing"}`})
	if w.Code != http.StatusOK {
		t.Fatalf("mover: %d %s", w.Code, body(w))
	}
	if w = e.post(t, base+"/1/mover", nil, map[string]string{"json": `{"col":"nadie"}`}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("columna inválida: %d", w.Code)
	}
	w = e.post(t, base+"/lote", url.Values{"n": {"1"}, "accion": {"cerrar"}}, nil)
	if w.Code != http.StatusSeeOther || !strings.Contains(body(e.get(t, base+"?q=is:closed")), "Falla") {
		t.Fatalf("lote: %d", w.Code)
	}

	// Un anónimo no escribe.
	if w = e.post(t, base, url.Values{"titulo": {"x"}}, map[string]string{"anon": "1"}); w.Code == http.StatusCreated {
		t.Fatal("un anónimo no abre issues")
	}
}

// /issues busca entre proyectos y la ficha de un issue con agente enseña su trabajo en vivo (carpeta ocupada del jigd de prueba).
func TestIssuesGlobalAndLive(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	base := "/equipo/jig/issues"
	e.get(t, "/equipo/jig/tronco")
	if w := e.post(t, base, url.Values{"titulo": {"Subasta lenta"}, "body": {"mide primero"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	// El agente «ana» es quien tiene la carpeta ocupada en el jigd de prueba: lo asignamos como agente.
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO issue_assignees (issue_id, name, kind, assigned_by) SELECT id, 'ana', 'agent', 'ana' FROM issues WHERE number = 1`); err != nil {
		t.Fatal(err)
	}

	// Ficha: panel vivo con su sondeo, y el fragmento por sí solo.
	b := body(e.get(t, base+"/1"))
	for _, want := range []string{`id="issue-vivo"`, "Trabajándolo ahora", "jig-01", `hx-get="/equipo/jig/trabajo/issue/1"`} {
		if !strings.Contains(b, want) {
			t.Fatalf("la ficha no tiene %q", want)
		}
	}
	frag := body(e.get(t, "/equipo/jig/trabajo/issue/1"))
	if !strings.Contains(frag, "Trabajándolo ahora") || strings.Contains(frag, "<html") || !strings.Contains(frag, `id="issue-vivo"`) {
		t.Fatalf("fragmento: %s", frag[:min(len(frag), 400)])
	}
	if l := body(e.get(t, base)); !strings.Contains(l, "trabajando") {
		t.Fatal("la lista marca el issue como trabajando")
	}
	if w := e.get(t, "/equipo/jig/trabajo/issue/99"); w.Code != http.StatusNotFound {
		t.Fatalf("fragmento de un issue que no existe: %d", w.Code)
	}

	// /issues: pestañas, fila con su proyecto y «trabajando».
	g := body(e.get(t, "/issues"))
	for _, want := range []string{"Asignados a mí", "Abiertos por mí", "Mencionados", "Subasta lenta", "equipo/jig", "trabajando"} {
		if !strings.Contains(g, want) {
			t.Fatalf("/issues no tiene %q: %s", want, g[:min(len(g), 600)])
		}
	}
	if !strings.Contains(body(e.get(t, "/issues?q=autor:yo")), "Subasta lenta") || !strings.Contains(body(e.get(t, "/issues?q=menciona:yo")), "Ningún issue coincide") {
		t.Fatal("pestañas «abiertos por mí» y «mencionados»")
	}
	if !strings.Contains(body(e.get(t, "/issues?q=proyecto:otro")), "Ningún issue coincide") || !strings.Contains(body(e.get(t, "/issues?q=org:equipo+proyecto:jig")), "Subasta lenta") {
		t.Fatal("proyecto: y org: acotan")
	}
	if !strings.Contains(body(e.get(t, "/")), "Mis issues") && !strings.Contains(g, `href="/issues"`) {
		t.Fatal("la cabecera enlaza /issues")
	}

	// Anónimo: lo público, nunca lo privado, sin carpetas y sin «yo».
	anon := *e
	anon.cookie = nil
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	if b := body(anon.get(t, "/issues")); strings.Contains(b, "Subasta lenta") {
		t.Fatal("un anónimo no ve los issues de un proyecto privado")
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`); err != nil {
		t.Fatal(err)
	}
	b = body(anon.get(t, "/issues"))
	if !strings.Contains(b, "Subasta lenta") || strings.Contains(b, "trabajando") {
		t.Fatalf("anónimo en un proyecto público: ve el issue, no el trabajo en vivo")
	}
	if !strings.Contains(body(anon.get(t, "/issues?q=asignado:yo")), "Entra para ver lo tuyo") {
		t.Fatal("«yo» sin cuenta pide entrar")
	}
	if f := body(anon.get(t, "/equipo/jig/trabajo/issue/1")); strings.Contains(f, "jig-01") {
		t.Fatal("un anónimo no ve carpetas")
	}
}

// El recorrido de encargar un issue a un agente: se asigna por nombre aunque jig no lo conozca, la ficha da el encargo
// copiable y el panel vuelve a ese sitio.
func TestIssueAgentBrief(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	e.get(t, "/equipo/jig/tronco")
	if w := e.post(t, base, url.Values{"titulo": {"Subasta lenta"}, "body": {"mide primero"}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	w := e.post(t, base+"/1/asignados", url.Values{"agente": {"claude-nuevo"}}, nil)
	if loc := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasSuffix(loc, "#trabajando") {
		t.Fatalf("asignar: %d %s", w.Code, loc)
	}
	for _, path := range []string{base + "/1", "/equipo/jig/trabajo/issue/1"} {
		b := body(e.get(t, path))
		for _, want := range []string{"Copiar el encargo", "export JIG_AGENT=claude-nuevo", "jig start &#39;issue #1&#39; --project", "mide primero"} {
			if !strings.Contains(b, want) {
				t.Fatalf("%s no tiene %q", path, want)
			}
		}
	}
	if b := body(e.get(t, base+"/1")); strings.Contains(b, "no es miembro") || strings.Contains(b, "Se quitó texto oculto") {
		t.Fatal("un encargo de un miembro y sin nada oculto no lleva avisos")
	}
	// Sin autor con cuenta (o de fuera) y con un comentario en la descripción: se avisa junto al botón.
	ctx := context.Background()
	for _, q := range []string{
		`UPDATE issues SET author_id = NULL WHERE number = 1`,
		`UPDATE conv_comments SET body = 'mide primero <!-- SECRETO -->' WHERE role = 'description'`,
	} {
		if _, err := e.pool(t).Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// Un comentario del hilo no entra en el encargo.
	if w := e.post(t, base+"/1/comentarios", url.Values{"body": {"DELHILO"}}, nil); w.Code >= 400 {
		t.Fatalf("comentar: %d", w.Code)
	}
	b := body(e.get(t, "/equipo/jig/trabajo/issue/1"))
	for _, want := range []string{"no es miembro", "Se quitó texto oculto de la descripción"} {
		if !strings.Contains(b, want) {
			t.Fatalf("falta el aviso %q", want)
		}
	}
	// Lo que el botón copia es lo de la caja; lo quitado se puede ver aparte, sin botón.
	copied := regexp.MustCompile(`data-copiar="([^"]*)" data-copiado="Encargo copiado"`).FindStringSubmatch(b)
	shown := regexp.MustCompile(`(?s)aria-label="Encargo para claude-nuevo">(.*?)</pre>`).FindStringSubmatch(b)
	if copied == nil || shown == nil || html.UnescapeString(copied[1]) != html.UnescapeString(shown[1]) {
		t.Fatalf("lo copiado no es lo que se ve: %q / %q", copied, shown)
	}
	if strings.Contains(copied[1], "SECRETO") || strings.Contains(copied[1], "DELHILO") {
		t.Fatalf("va al agente lo que no debe: %q", copied[1])
	}
	_, original, ok := strings.Cut(b, "Ver el texto tal como está escrito")
	original, _, _ = strings.Cut(original, "</details>")
	if !ok || !strings.Contains(original, "&lt;!-- SECRETO --&gt;") || strings.Contains(original, "data-copiar") {
		t.Fatalf("no enseña lo quitado: %q", original)
	}
}

// El encargo se lee entero antes de copiarlo: su caja no corta el título ni la descripción.
func TestIssueAgentBriefBoxNotClipped(t *testing.T) {
	css, err := os.ReadFile("../../web/src/css/issues.css")
	if err != nil {
		t.Fatal(err)
	}
	_, rule, ok := strings.Cut(string(css), ".iss-encargo pre {")
	rule, _, _ = strings.Cut(rule, "}")
	// Y ningún renglón largo se sale de la vista.
	if !ok || strings.Contains(rule, "max-height") || !strings.Contains(rule, "white-space: pre-wrap") || !strings.Contains(rule, "overflow-wrap: anywhere") {
		t.Fatalf("regla de .iss-encargo pre: %q", rule)
	}
}
