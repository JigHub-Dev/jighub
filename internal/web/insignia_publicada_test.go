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

// La insignia de cobertura está apagada de fábrica; publicada se ve sin cuenta solo si el proyecto es público y, si no, con
// sesión y permiso o con la clave de insignias, que se puede anular.
func TestInsigniaDeCoberturaPublicada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "cob", Name: "Cob", JigdProject: "cob", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO analysis_report (project_id, tx, kind, tool, lines_total, lines_covered) VALUES ($1, 1, 'coverage', 'go', 200, 165)`, p.ID); err != nil {
		t.Fatal(err)
	}
	const badge = "/equipo/cob/insignia/cobertura.svg"
	const settings = "/equipo/cob/ajustes/insignias"
	anon := &env{h: e.h}
	expect(t, anon.get(t, badge), http.StatusNotFound)
	e.login(t)
	expect(t, e.get(t, badge), http.StatusNotFound) // sin publicar, tampoco a quien mantiene
	if w := e.cpost(t, settings, url.Values{"insignia": {"cobertura"}, "publicar": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("publicar: %d\n%s", w.Code, body(w))
	}
	w := e.get(t, badge)
	expect(t, w, http.StatusOK, "cobertura: 82 %")
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("la de un privado no se guarda en cachés: %q", got)
	}
	expect(t, anon.get(t, badge), http.StatusNotFound)
	expect(t, anon.get(t, badge+"?clave=jhi_mala"), http.StatusNotFound)

	out := body(e.cpost(t, settings+"/clave", url.Values{}))
	key := regexp.MustCompile(`jhi_[A-Za-z0-9_-]{43}`).FindString(out)
	if key == "" {
		t.Fatalf("no enseña la clave:\n%s", out)
	}
	expect(t, anon.get(t, badge+"?clave="+key), http.StatusOK, "82 %")
	expect(t, anon.get(t, "/equipo/cob/insignia/propuestas.svg?clave="+key), http.StatusNotFound) // cada una se publica aparte
	expect(t, anon.get(t, "/equipo/cob/analisis?clave="+key), http.StatusNotFound)                // la clave no abre nada más
	if strings.Contains(body(e.get(t, "/equipo/cob/ajustes")), key) {
		t.Error("la clave solo se enseña al crearla")
	}
	if w := e.cpost(t, settings+"/clave/quitar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("anular: %d", w.Code)
	}
	expect(t, anon.get(t, badge+"?clave="+key), http.StatusNotFound)

	if _, err := e.pl.Exec(ctx, "UPDATE projects SET visibility = 'public' WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, badge), http.StatusOK, "82 %")
	if w := e.cpost(t, settings, url.Values{"insignia": {"cobertura"}, "publicar": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar: %d", w.Code)
	}
	expect(t, anon.get(t, badge), http.StatusNotFound)
	if w := e.cpost(t, settings, url.Values{"insignia": {"version"}, "publicar": {"1"}}); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("una insignia que no es de estas: %d", w.Code)
	}
}
