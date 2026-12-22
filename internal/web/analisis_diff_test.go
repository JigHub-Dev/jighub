package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Las marcas del diff y borrar un informe: solo quien puede entrar cambios las ve, el diff no pide nada sin informes y al
// borrar el informe dejan de salir.
func TestAnalisisEnElDiffYBorrarInforme(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	const marks = "/equipo/jig/cambio/2/analisis.json?archivo=README.md"
	const files = "/equipo/jig/cambio/2/archivos"
	e.login(t)
	if out := body(e.get(t, files)); strings.Contains(out, "data-analisis") {
		t.Error("sin informes la isla no tiene que pedir marcas")
	}
	var report string
	if err := e.pl.QueryRow(ctx, `INSERT INTO analysis_report (project_id, tx, kind, tool, results) VALUES ($1, 2, 'coverage', 'lcov', 1) RETURNING id::text`,
		p.ID).Scan(&report); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO analysis_coverage (report_id, project_id, path, lines_total, lines_covered, hit, miss)
		VALUES ($1, $2, 'README.md', 2, 1, '{1,1}', '{2,2}')`, report, p.ID); err != nil {
		t.Fatal(err)
	}

	if out := body(e.get(t, files)); !strings.Contains(out, `data-analisis="/equipo/jig/cambio/2/analisis.json"`) {
		t.Errorf("la pestaña «Archivos» no dice de dónde salen las marcas:\n%s", out)
	}
	w := e.get(t, marks)
	marcas := body(w)
	for _, want := range []string{`"1":{"c":"an-cubierta","t":"cubierta"}`, `"2":{"c":"an-sin-cubrir","t":"sin cubrir"}`} {
		if w.Code != http.StatusOK || !strings.Contains(marcas, want) {
			t.Errorf("marcas: %d, falta %s en %s", w.Code, want, marcas)
		}
	}
	if w := e.get(t, "/equipo/jig/cambio/2/analisis.json?archivo=no-esta.go"); w.Code != http.StatusOK || !strings.Contains(body(w), `"lines":{}`) {
		t.Errorf("un archivo que no está: %d %s", w.Code, body(w))
	}

	// Un resultado de dos líneas se cuenta una sola vez, con herramienta, regla, gravedad y mensaje, y las dos lo señalan.
	var sarif string
	if err := e.pl.QueryRow(ctx, `INSERT INTO analysis_report (project_id, tx, kind, tool, results) VALUES ($1, 2, 'sarif', 'vet', 1) RETURNING id::text`,
		p.ID).Scan(&sarif); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO analysis_finding (report_id, project_id, rank, fingerprint, rule_id, level, severity, path, line, end_line, message)
		VALUES ($1, $2, 1, 'h', 'G101', 'error', 'high', 'README.md', 1, 2, 'zzclave a la vista')`, sarif, p.ID); err != nil {
		t.Fatal(err)
	}
	got := body(e.get(t, marks))
	for _, want := range []string{`"r":[0]`, `"tool":"vet"`, `"rule":"G101"`, `"severity":"Alta"`, `"message":"zzclave a la vista"`} {
		if !strings.Contains(got, want) {
			t.Errorf("resultado en el diff: falta %s en %s", want, got)
		}
	}
	if n := strings.Count(got, `"rule":"G101"`); n != 1 {
		t.Errorf("el resultado va %d veces: %s", n, got)
	}

	cookie := e.cookie
	e.cookie = nil
	if w := e.get(t, marks); w.Code != http.StatusNotFound || strings.Contains(body(w), "an-cubierta") || strings.Contains(body(w), "zzclave") {
		t.Errorf("anónimo: %d %s", w.Code, body(w))
	}
	if w := e.get(t, files); strings.Contains(body(w), "zzclave") || strings.Contains(body(w), "data-analisis") {
		t.Errorf("anónimo en «Archivos»: %s", body(w))
	}
	e.cookie = cookie

	if out := body(e.get(t, "/equipo/jig/analisis")); !strings.Contains(out, "/analisis/informes/"+report+"/borrar") {
		t.Errorf("la página no ofrece borrar el informe:\n%s", out)
	}
	if w := e.postForm(t, "/equipo/jig/analisis/informes/"+report+"/borrar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d %s", w.Code, body(w))
	}
	if w := e.get(t, marks); strings.Contains(body(w), "an-cubierta") {
		t.Errorf("tras borrar siguen las marcas: %s", body(w))
	}
}
