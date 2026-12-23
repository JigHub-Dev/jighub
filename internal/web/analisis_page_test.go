package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/store"
	"jighub/internal/web"
	"jighub/internal/web/vistas/vcodigo"
)

// Ni en un proyecto público ve los resultados quien no puede entrar cambios; el texto del informe se pinta como texto.
func TestPantallaDeAnalisis(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "an", Name: "An", JigdProject: "an", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO analysis_report (project_id, tx, kind, tool, results) VALUES ($1, 1, 'sarif', 'vet', 1)`,
		`INSERT INTO analysis_finding (report_id, project_id, rank, fingerprint, level, path, line, message)
			SELECT id, project_id, 1, 'h', 'error', 'a.go', 3, '<script>alert(1)</script>' FROM analysis_report WHERE project_id = $1`,
	} {
		if _, err := e.pl.Exec(ctx, sql, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	const page = "/equipo/an/analisis"

	if w := e.get(t, page); w.Code != http.StatusForbidden || strings.Contains(body(w), "alert(1)") {
		t.Fatalf("anónimo: %d\n%s", w.Code, body(w))
	}
	e.login(t)
	w := e.get(t, page)
	out := body(w)
	if w.Code != http.StatusOK {
		t.Fatalf("dueña: %d\n%s", w.Code, out)
	}
	for _, want := range []string{"&lt;script&gt;alert(1)", "a.go:3", "Descartar resultado"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(out, "<script>alert(1)") {
		t.Error("el mensaje se pintó como HTML")
	}
}

// Los ajustes de los informes son de quien mantiene.
func TestAjustesDeAnalisis(t *testing.T) {
	e := newEnv(t)
	const page = "/equipo/jig/ajustes/analisis"
	if w := e.cpost(t, page, url.Values{"gravedad": {"high"}}); w.Code == http.StatusOK {
		t.Fatalf("anónimo guardó: %d", w.Code)
	}
	var rows int
	count := func() int {
		if err := e.pl.QueryRow(context.Background(), "SELECT count(*) FROM analysis_settings").Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if count() != 0 {
		t.Fatal("un rechazo guardó ajustes")
	}
	e.login(t)
	if w := e.get(t, page); w.Code != http.StatusOK || !strings.Contains(body(w), "jighub/cobertura") {
		t.Fatalf("dueña: %d\n%s", w.Code, body(w))
	}
	if w := e.cpost(t, page, url.Values{"cobertura": {"ciento"}}); w.Code != http.StatusUnprocessableEntity || count() != 0 {
		t.Fatalf("cobertura que no es un número: %d", w.Code)
	}
	if w := e.cpost(t, page, url.Values{"gravedad": {"high"}, "cobertura": {"70"}, "aviso": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d\n%s", w.Code, body(w))
	}
	if out := body(e.get(t, page)); !strings.Contains(out, `value="70"`) || !strings.Contains(out, `value="high" selected`) {
		t.Errorf("no enseña lo guardado:\n%s", out)
	}
}

// El filtro de la dirección solo acota con valores conocidos.
func TestFiltroDeAnalisis(t *testing.T) {
	got := web.AnalysisPickFor(url.Values{"herramienta": {"vet"}, "gravedad": {"high"}, "nivel": {"inventado"}, "seguridad": {"1"}})
	if (got != vcodigo.AnalysisPick{Tool: "vet", Severity: "high", Security: true}) || !got.Any() {
		t.Errorf("filtro: %+v", got)
	}
	if web.AnalysisPickFor(url.Values{"gravedad": {"todo"}}).Any() {
		t.Error("lo desconocido no acota")
	}
}

// «Abrir un issue» no se ofrece con lo de seguridad, y el mensaje del informe va entre vallas que no puede cerrar.
func TestIssueDesdeUnResultado(t *testing.T) {
	f := analysis.Finding{Tool: "vet", RuleID: "R1", Path: "a.go", Line: 3, Tx: 2, Message: "mira ``` @ana #1"}
	got := web.AnalysisIssueHref("https://hub.example.com", "/a/b", f)
	u, err := url.Parse(got)
	if err != nil || u.Path != "/a/b/issues/nuevo" {
		t.Fatalf("dirección: %q %v", got, err)
	}
	body := u.Query().Get("cuerpo")
	if !strings.Contains(body, "````text\nmira ``` @ana #1\n````") || !strings.Contains(u.Query().Get("titulo"), "R1 en a.go") {
		t.Errorf("cuerpo: %q", body)
	}
	f.Security = true
	if web.AnalysisIssueHref("https://hub.example.com", "/a/b", f) != "" {
		t.Error("lo de seguridad no se copia a un issue")
	}
}
