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

// seedGaleria prepara dos organizaciones. «equipo» tiene un proyecto público que pide aparecer (jig) y uno privado; «otra» tiene uno público sin pedir aparecer y uno privado.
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
		listed                 bool
	}{
		{equipo, "jig", "public", "Control de versiones para agentes", "agentes", true},
		{equipo, "secreto", "private", "Frase reservada de equipo", "reservado", true},
		{otra, "abierto", "public", "Publico que no pide salir", "callado", false},
		{otra, "boveda", "private", "Frase reservada de otra", "cerrado", true},
	} {
		if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: p.org.ID, Slug: p.slug, Name: p.slug, JigdProject: p.slug, Visibility: p.vis}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = $3, listed = $4, description = $5, topics = ARRAY[$6::text] WHERE org_id = $1 AND slug = $2`,
			p.org.ID, p.slug, p.vis, p.listed, p.desc, p.topic); err != nil {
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
		nada(t, path, b, append(secretos, "/otra/abierto", "callado")...)
	}
	inicio := expect(t, anon.get(t, "/"), 200, "jighub aloja proyectos de jig", "Documentación", `href="/entrar"`, `href="/equipo/jig/"`, "Control de versiones para agentes")
	nada(t, "/ sin cuenta", inicio, `href="/proyectos"`, `href="/orgs"`, "Elegir proyecto")
	expect(t, anon.get(t, "/?q=versiones"), 200, "1 proyecto", `href="/equipo/jig/"`)
	expect(t, anon.get(t, "/?q=reservada"), 200, "Ningún proyecto con «reservada»")
	nada(t, "/equipo/secreto/portada", body(anon.get(t, "/equipo/secreto/portada")), "Frase reservada")
	if w := anon.get(t, "/equipo/secreto/portada"); w.Code == http.StatusOK {
		t.Error("la portada de un privado no se sirve sin sesión")
	}

	// Con cuenta de «equipo»: ve lo suyo, nunca lo privado de la otra organización.
	e.login(t)
	b := expect(t, e.get(t, "/"), 200, `href="/equipo/jig/"`, `href="/equipo/secreto/"`, "Frase reservada de equipo")
	nada(t, "/ con sesión", b, "boveda", "Frase reservada de otra", "cerrado", "jighub aloja proyectos de jig")
	nada(t, "/?q= con sesión", body(e.get(t, "/?q=reservada+de+otra")), "/otra/boveda")
}

func TestGaleriaEnNubeSoloPublicosListados(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.login(t)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir()}
	cloud, err := web.New(context.Background(), cfg, e.pl, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	e.h = cloud.Handler()
	// Incluso el dueño ve en el inicio solo lo público que pide aparecer: sus proyectos están en «Proyectos».
	b := expect(t, e.get(t, "/"), 200, `href="/equipo/jig/"`)
	nada(t, "/ en la nube", b, "/equipo/secreto", "Frase reservada", "/otra/abierto", "boveda")
}

// La pestaña «Esta semana» existe y, sin nada verificado, lo dice en vez de enseñar proyectos.
func TestGaleriaEstaSemanaSinNadaVerificado(t *testing.T) {
	e := newEnv(t)
	seedGaleria(t, e)
	e.login(t)
	b := expect(t, e.get(t, "/?orden=semana"), 200, "Nada verificado esta semana", "Esta semana")
	nada(t, "/?orden=semana", b, `href="/equipo/jig/"`)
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
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET listed = true WHERE slug LIKE 'muestra-%'`); err != nil {
		t.Fatal(err)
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
