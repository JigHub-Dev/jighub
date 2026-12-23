package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

// La página de un @N dice cuántas de sus líneas nuevas quedaron cubiertas y cuáles no; sin cobertura de ese @N no dice nada.
func TestCoberturaDeLoCambiadoEnElCambio(t *testing.T) {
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
	const change = "/equipo/jig/cambio/2"
	e.login(t)
	if out := body(e.get(t, change)); strings.Contains(out, "De las líneas que añade") {
		t.Error("sin informes no hay cuenta")
	}
	var report string
	if err := e.pl.QueryRow(ctx, `INSERT INTO analysis_report (project_id, tx, kind, tool, results) VALUES ($1, 2, 'coverage', 'lcov', 1) RETURNING id::text`,
		p.ID).Scan(&report); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO analysis_coverage (report_id, project_id, path, lines_total, lines_covered, hit, miss)
		VALUES ($1, $2, 'a.go', 3, 2, '{2,3}', '{1,1}')`, report, p.ID); err != nil {
		t.Fatal(err)
	}
	// @2 solo añade la línea 1 de a.go, que es la que no se cubrió.
	out := body(e.get(t, change))
	for _, want := range []string{"cubiertas 0 de 1", "Líneas nuevas sin cubrir en 1 archivo", "a.go"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}
