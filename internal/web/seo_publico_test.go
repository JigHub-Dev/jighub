package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/politica"
	"jighub/internal/store"
)

// Lo que se comparte de la wiki, un tema y una organización: solo sin sesión y solo de lo que cualquiera ve.
func TestCompartirWikiTemaYOrganizacion(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana).create(t, "Guia", "<!-- nota interna -->\nCómo [probar](https://example.com/p) el [[tronco]].", "")
	anon := &env{h: w.h, q: w.q}
	b := expect(t, anon.get(t, wikiBase+"/guia"), 200, `og:title" content="Guia · Wiki de equipo/jig"`,
		`name="description" content="Cómo probar el tronco."`, `rel="canonical" href="http://localhost:8080/equipo/jig/wiki/guia"`)
	if strings.Contains(b, `content="nota interna`) {
		t.Error("un comentario no sale en la tarjeta")
	}
	expect(t, anon.get(t, wikiBase), 200, `og:title" content="Wiki de equipo/jig"`)
	if b := body(anon.get(t, wikiBase+"?q=probar")); strings.Contains(b, "og:title") {
		t.Error("una búsqueda en la wiki no pone nada propio")
	}
	if b := body(w.get(t, wikiBase+"/guia")); strings.Contains(b, "og:title") {
		t.Error("con sesión no hay metadatos")
	}

	w.sql(t, `UPDATE projects SET topics = '{agentes}', listed = true WHERE id = $1`, w.project.ID)
	expect(t, anon.get(t, "/?"+url.Values{"tema": {"agentes"}}.Encode()), 200, `og:title" content="Proyectos sobre agentes en jighub"`)
	if b := body(anon.get(t, "/?tema=no-existe")); strings.Contains(b, "og:title") {
		t.Error("un tema sin nada público no pone nada propio")
	}
	expect(t, anon.get(t, "/equipo"), 200, `og:title" content="Equipo en jighub"`)

	w.sql(t, `UPDATE projects SET quarantined_at = now() WHERE id = $1`, w.project.ID)
	for _, p := range []string{wikiBase, wikiBase + "/guia", "/?tema=agentes"} {
		if b := body(anon.get(t, p)); strings.Contains(b, "og:title") {
			t.Errorf("un proyecto retirado no pone nada propio: %s", p)
		}
	}
	if b := body(anon.get(t, "/equipo")); strings.Contains(b, "proyectos públicos y el estado") || strings.Contains(b, "Proyectos públicos de Equipo en jighub: 1") {
		t.Error("un proyecto retirado no se cuenta en lo que se comparte de la organización")
	}
}

// El mapa del sitio se arma en cada petición y se apaga, con robots.txt, donde no hay visitas sin cuenta.
func TestMapaDelSitioSinCopiasYApagado(t *testing.T) {
	w := newWikiEnv(t)
	w.as(w.ana).create(t, "Guia", "Texto.", "")
	w.sql(t, `UPDATE projects SET listed = true WHERE id = $1`, w.project.ID)
	anon := &env{h: w.h, q: w.q}
	page := "<loc>http://localhost:8080/equipo/jig/wiki/guia</loc>"
	expect(t, anon.get(t, "/sitemap.xml"), 200, page)

	w.sql(t, `UPDATE projects SET quarantined_at = now() WHERE id = $1`, w.project.ID)
	if b := body(anon.get(t, "/sitemap.xml")); strings.Contains(b, "equipo/jig") {
		t.Errorf("un proyecto retirado sale del mapa al momento: %s", b)
	}
	w.sql(t, `UPDATE projects SET quarantined_at = NULL, visibility = 'private' WHERE id = $1`, w.project.ID)
	if b := body(anon.get(t, "/sitemap.xml")); strings.Contains(b, "equipo/jig") {
		t.Errorf("un proyecto privado no está en el mapa: %s", b)
	}

	for _, set := range []struct{ key, value string }{{politica.SettingMaxVisibility, politica.Internal}, {politica.SettingPrivateMode, "true"}} {
		if err := w.q.SetInstanceSetting(context.Background(), store.SetInstanceSettingParams{Key: set.key, Value: set.value}); err != nil {
			t.Fatal(err)
		}
		if b := expect(t, anon.get(t, "/robots.txt"), 200, "Disallow: /\n"); strings.Contains(b, "Sitemap:") {
			t.Errorf("sin visitas sin cuenta, robots no anuncia el mapa: %s", b)
		}
		if res := anon.get(t, "/sitemap.xml"); res.Code == 200 {
			t.Errorf("sin visitas sin cuenta no hay mapa (%s): %d", set.key, res.Code)
		}
	}
}

// Una lista con filtros dice que la canónica es la lista entera; con solo la página, ella misma. Con sesión o en privado, nada.
func TestCanonicaDeLasListas(t *testing.T) {
	w := newWikiEnv(t)
	anon := &env{h: w.h, q: w.q}
	for path, want := range map[string]string{
		"/equipo/jig/issues?q=algo&pagina=3":            "/equipo/jig/issues",
		"/equipo/jig/issues?pagina=3":                   "/equipo/jig/issues?pagina=3",
		"/equipo/jig/versiones?orden=antiguas&pagina=1": "/equipo/jig/versiones",
		wikiBase + "?q=probar":                          "/equipo/jig/wiki",
		"/u/ana?pestana=seguidores":                     "/u/ana",
	} {
		if got := anon.get(t, path).Header().Get("Link"); got != "<http://localhost:8080"+want+`>; rel="canonical"` {
			t.Errorf("canónica de %s: %q", path, got)
		}
	}
	if got := w.get(t, "/equipo/jig/issues?q=algo").Header().Get("Link"); strings.Contains(got, "canonical") {
		t.Errorf("con sesión no hay canónica: %q", got)
	}
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	if got := anon.get(t, "/equipo/jig/issues?q=algo").Header().Get("Link"); got != "" {
		t.Errorf("lo privado no dice nada: %q", got)
	}
}
