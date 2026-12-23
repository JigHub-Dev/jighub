package web_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/store"
)

// /orgs/{org}/dependencias junta los avisos de los proyectos en los que quien mira puede entrar cambios; los de otra
// organización no salen y sin sesión no se enseña nada.
func TestAvisosDeDependenciasDeOrganizacionWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: equipo.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: ajena.ID, Slug: "zzuso", Name: "Zzuso", JigdProject: "zzuso", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		p   store.Project
		pkg string
	}{{mine, "example.com/propio"}, {other, "example.com/zzajeno"}} {
		if _, err := e.pl.Exec(ctx, `INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, first_tx)
			VALUES ($1, 'Go', $2, '1.0.0', 'GO-2026-0001', 'high', 1)`, x.p.ID, x.pkg); err != nil {
			t.Fatal(err)
		}
	}
	const page = "/orgs/equipo/dependencias"
	b := expect(t, e.get(t, page), 200, "example.com/propio", "GO-2026-0001", "/equipo/jig/dependencias")
	notContain(t, "otra organización", b, "zzajeno", "zzuso")
	b = expect(t, e.get(t, page+"?gravedad=low"), 200, "Ninguno de esa gravedad")
	notContain(t, "filtrado", b, "example.com/propio")

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
}
