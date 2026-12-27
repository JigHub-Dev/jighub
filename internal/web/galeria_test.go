package web_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/store"
	"jighub/internal/web"
)

// seedGaleria prepara dos organizaciones, cada una con un proyecto público (jig en «equipo», abierto en «otra») y uno privado.
func seedGaleria(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	estrenada(t, e)
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		org                    store.Organization
		slug, vis, desc, topic string
	}{
		{equipo, "jig", "public", "Control de versiones para agentes", "agentes"},
		{equipo, "secreto", "private", "Frase reservada de equipo", "reservado"},
		{otra, "abierto", "public", "Publico de la otra", "callado"},
		{otra, "boveda", "private", "Frase reservada de otra", "cerrado"},
	} {
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: p.org.ID, Slug: p.slug, Name: p.slug, JigdProject: p.slug, Visibility: p.vis}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = $3, description = $4, topics = ARRAY[$5::text] WHERE org_id = $1 AND slug = $2`,
			p.org.ID, p.slug, p.vis, p.desc, p.topic); err != nil {
			t.Fatal(err)
		}
	}
}

// estrenada registra a alguien para que el inicio ya no pida crear la primera cuenta. Se fecha mañana: la primera cuenta sigue siendo la que entra con login.
func estrenada(t *testing.T, e *env) {
	t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "previa", DisplayName: "Previa"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET created_at = now() + interval '1 day' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
}

// nada comprueba que de lo que no se ve no salga ni el nombre, ni la frase, ni el tema, ni la portada.
func nada(t *testing.T, path, b string, hidden ...string) {
	t.Helper()
	for _, h := range hidden {
		if strings.Contains(b, h) {
			t.Errorf("%s no debería nombrar %q", path, h)
		}
	}
}

func TestGaleriaPermisosEnEmpresa(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	anon := &env{h: e.h, q: e.q}
	secretos := []string{">secreto<", "Frase reservada", "reservado", "/equipo/secreto", "boveda", "cerrado"}

	for _, path := range []string{"/", "/?orden=nuevos", "/?q=secreto", "/?q=reservada", "/?tema=reservado", "/?pagina=2"} {
		w := anon.get(t, path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, w.Code)
		}
		b := body(w)
		if strings.HasPrefix(path, "/?q=") || strings.HasPrefix(path, "/?tema=") { // lo escrito vuelve en el campo y en el chip elegido
			nada(t, path, b, "/equipo/secreto", "/otra/boveda", "Frase reservada")
			continue
		}
		nada(t, path, b, secretos...)
	}
	inicio := expect(t, anon.get(t, "/"), 200, "jighub aloja proyectos de jig", "Documentación", `href="/entrar"`, `href="/equipo/jig/"`, `href="/otra/abierto/"`, "Control de versiones para agentes")
	nada(t, "/ sin cuenta", inicio, `href="/proyectos"`, `href="/orgs"`, "Elegir proyecto")
	expect(t, anon.get(t, "/?q=versiones"), 200, "1 proyecto", `href="/equipo/jig/"`)
	expect(t, anon.get(t, "/?q=reservada"), 200, "Ningún proyecto con «reservada»")
	nada(t, "/equipo/secreto/portada", body(anon.get(t, "/equipo/secreto/portada")), "Frase reservada")
	if w := anon.get(t, "/equipo/secreto/portada"); w.Code == http.StatusOK {
		t.Error("la portada de un privado no se sirve sin sesión")
	}

	// Con cuenta de «equipo»: ve lo suyo, nunca lo privado de la otra organización.
	e.login(t)
	b := expect(t, e.get(t, "/?orden=movimiento"), 200, `href="/equipo/jig/"`, `href="/equipo/secreto/"`, "Frase reservada de equipo")
	nada(t, "/ con sesión", b, "boveda", "Frase reservada de otra", "cerrado", "jighub aloja proyectos de jig")
	nada(t, "/?q= con sesión", body(e.get(t, "/?q=reservada+de+otra")), "/otra/boveda")
}

func TestGaleriaEnNubeSoloPublicos(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.login(t)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir()}
	cloud, err := web.New(context.Background(), cfg, e.pl, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	e.h = cloud.Handler()
	// Incluso el dueño ve en la galería solo lo público: sus proyectos están en «Proyectos».
	b := expect(t, e.get(t, "/?orden=movimiento"), 200, `href="/equipo/jig/"`, `href="/otra/abierto/"`)
	nada(t, "/ en la nube", b, "/equipo/secreto", "Frase reservada", "boveda")
}

// Un proyecto público sale en el inicio, en Explorar, en los temas y en el mapa del sitio sin activar nada; uno privado no sale
// en ninguno, y el cambio de visibilidad se nota en la petición siguiente.
func TestPublicoSaleSoloYPrivadoNunca(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.sql(t, `UPDATE projects SET description = '' WHERE slug = 'abierto'`)
	e.sql(t, `INSERT INTO project_gallery (project_id, org_id, score, sunk, summary, changed_at, tip, computed_at)
		SELECT id, org_id, 0.1, false, 'Primera frase del README de ' || slug || '.', now(), 1, now() FROM projects WHERE slug IN ('abierto', 'boveda')`)
	anon := &env{h: e.h, q: e.q}
	paths := []string{"/", "/?orden=nuevos", "/api/v1/explore", "/api/v1/topics", "/sitemap.xml"}
	get := func(path string) string {
		t.Helper()
		return expect(t, anon.get(t, path), http.StatusOK)
	}
	deEquipo := []string{"/equipo/secreto", `"secreto"`, "Frase reservada de equipo", "reservado"}
	boveda := []string{"/otra/boveda", `"boveda"`, "Frase reservada de otra", "cerrado", "README de boveda"}
	for _, path := range paths {
		b := get(path)
		nada(t, path, b, deEquipo...)
		nada(t, path, b, boveda...)
	}
	expect(t, anon.get(t, "/"), 200, `href="/otra/abierto/"`, "Primera frase del README de abierto.")
	expect(t, anon.get(t, "/api/v1/explore"), 200, `"abierto"`)
	expect(t, anon.get(t, "/api/v1/topics"), 200, "callado")
	expect(t, anon.get(t, "/sitemap.xml"), 200, "<loc>http://localhost:8080/otra/abierto/</loc>")

	// Un archivado no sale en el inicio, pero sí al explorar, con su marca.
	e.sql(t, `UPDATE projects SET archived_at = now() WHERE slug = 'abierto'`)
	for _, path := range []string{"/", "/?orden=nuevos"} {
		nada(t, path+" con un archivado", get(path), `href="/otra/abierto/"`)
	}
	for _, path := range []string{"/?q=abierto", "/?tema=callado"} {
		expect(t, anon.get(t, path), 200, `href="/otra/abierto/"`, "Archivado")
	}
	expect(t, anon.get(t, "/api/v1/explore"), 200, `"abierto"`)

	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'abierto'`)
	for _, path := range paths {
		nada(t, path+" tras pasar a privado", get(path), "/otra/abierto", `"abierto"`, "README de abierto", "callado")
	}

	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'boveda'`)
	expect(t, anon.get(t, "/"), 200, `href="/otra/boveda/"`)
	expect(t, anon.get(t, "/api/v1/explore"), 200, `"boveda"`)
	expect(t, anon.get(t, "/api/v1/topics"), 200, "cerrado")
	expect(t, anon.get(t, "/sitemap.xml"), 200, "<loc>http://localhost:8080/otra/boveda/</loc>")
	for _, path := range paths {
		nada(t, path, get(path), deEquipo...)
	}
}

// La pestaña «Esta semana» existe y, sin nada verificado, lo dice en vez de enseñar proyectos.
func TestGaleriaEstaSemanaSinNadaVerificado(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.login(t)
	b := expect(t, e.get(t, "/?orden=semana"), 200, "Nada verificado esta semana", "Esta semana")
	nada(t, "/?orden=semana", b, `href="/equipo/jig/"`)
}

// Sin cuenta, una semana sin nada verificado no manda a entrar: hay proyectos públicos en las otras pestañas.
func TestGaleriaEstaSemanaVaciaSinCuentaNoPideEntrar(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	anon := &env{h: e.h, q: e.q}
	e.login(t)
	expect(t, anon.get(t, "/?orden=semana"), 200, "Nada verificado esta semana", "Esta semana")
}

func TestGaleriaSinNadaPublicoPideEntrar(t *testing.T) {
	e := newEnv(t)
	anon := &env{h: e.h, q: e.q}
	e.login(t) // la instalación ya tiene dueño
	w := anon.get(t, "/")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/entrar") {
		t.Errorf("sin nada público: %d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestGaleriaHundeLoRotoYPagina(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	ctx := context.Background()
	equipo, _ := e.q.GetOrgBySlug(ctx, "equipo")
	for i := range 26 {
		slug := fmt.Sprintf("muestra-%02d", i)
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: equipo.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	// Los de muestra, sanos con pocos puntos; jig con más; muestra-07 roto (hundido) aunque sea el de más puntos.
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO project_gallery (project_id, org_id, score, sunk, changed_at, tip, computed_at)
		SELECT id, org_id, 0.1, false, now() - interval '1 day', 1, now() FROM projects WHERE slug LIKE 'muestra-%' AND slug <> 'muestra-07'`); err != nil {
		t.Fatal(err)
	}
	for slug, v := range map[string]struct {
		score float64
		sunk  bool
	}{"jig": {0.5, false}, "muestra-07": {0.9, true}} {
		if _, err := e.pool(t).Exec(ctx, `INSERT INTO project_gallery (project_id, org_id, score, sunk, changed_at, tip, computed_at)
			SELECT id, org_id, $2, $3, now(), 1, now() FROM projects WHERE slug = $1`, slug, v.score, v.sunk); err != nil {
			t.Fatal(err)
		}
	}
	anon := &env{h: e.h, q: e.q}
	b := expect(t, anon.get(t, "/"), 200, "?pagina=2")
	if n := strings.Count(b, `class="gal-item"`); n != 24 {
		t.Errorf("24 tarjetas por página, hay %d", n)
	}
	if i := strings.Index(b, `href="/equipo/jig/"`); i < 0 || i > strings.Index(b, `href="/equipo/muestra-`) {
		t.Error("el sano va primero")
	}
	nada(t, "página 1", b, `href="/equipo/muestra-07/"`)
	expect(t, anon.get(t, "/?pagina=2"), 200, `href="/equipo/muestra-07/"`)
}
