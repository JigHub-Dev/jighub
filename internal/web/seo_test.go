package web_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
	"jighub/internal/web"
)

// seoEnv prepara «equipo/jig», con descripción y temas, y «equipo/lado», los dos privados: cada prueba cambia la visibilidad.
func seoEnv(t *testing.T) (e *env, jig, side store.Project) {
	t.Helper()
	e = newEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET description='Control de versiones para agentes', topics='{agentes,jig}' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	side, err = e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "lado", Name: "lado", JigdProject: "lado", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	return e, jig, side
}

func setVis(t *testing.T, e *env, p store.Project, vis string) {
	t.Helper()
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility=$2 WHERE id=$1`, p.ID, vis); err != nil {
		t.Fatal(err)
	}
}

func TestSEOMetadatosPublicosYNoindexPrivado(t *testing.T) {
	e, jig, _ := seoEnv(t)
	anon := &env{h: e.h, q: e.q}

	// Privado: sin sesión no existe; con sesión lleva noindex y ningún metadato social.
	if w := anon.get(t, "/equipo/jig/"); w.Code != http.StatusNotFound {
		t.Fatalf("privado sin sesión: %d", w.Code)
	}
	e.login(t)
	b := expect(t, e.get(t, "/equipo/jig/"), 200, `<meta name="robots" content="noindex">`)
	for _, no := range []string{"og:title", "og:image", `rel="canonical"`, "Control de versiones para agentes\"", "twitter:card"} {
		if strings.Contains(b, no) {
			t.Errorf("un proyecto privado no lleva %q en el head", no)
		}
	}
	if w := e.get(t, "/equipo/jig/tarjeta.png"); w.Code != 404 {
		t.Errorf("la tarjeta de un privado es un 404 también con sesión: %d", w.Code)
	}

	// Público: metadatos completos sin sesión.
	setVis(t, e, jig, "public")
	b = expect(t, anon.get(t, "/equipo/jig/"), 200,
		`<meta name="description" content="Control de versiones para agentes">`,
		`<link rel="canonical" href="http://localhost:8080/equipo/jig/">`,
		`<meta property="og:title" content="equipo/jig">`,
		`<meta property="og:type" content="website">`,
		`<meta property="og:url" content="http://localhost:8080/equipo/jig/">`,
		`<meta property="og:image" content="http://localhost:8080/equipo/jig/tarjeta.png?v=`,
		`<meta property="og:site_name" content="jighub">`,
		`<meta property="og:locale" content="es">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:image" content="http://localhost:8080/equipo/jig/tarjeta.png?v=`)
	if strings.Contains(b, "noindex") {
		t.Errorf("un proyecto público se indexa")
	}
	// Con sesión, la misma página vuelve a noindex.
	b = expect(t, e.get(t, "/equipo/jig/"), 200, `content="noindex"`)
	if strings.Contains(b, "og:title") {
		t.Errorf("con sesión no hay metadatos sociales")
	}
	// Código, archivo y cambio: metadatos propios.
	expect(t, anon.get(t, "/equipo/jig/archivo/README.md"), 200, `og:title" content="README.md · equipo/jig"`, `rel="canonical" href="http://localhost:8080/equipo/jig/archivo/README.md"`)
	expect(t, anon.get(t, "/equipo/jig/cambio/1"), 200, `og:title" content="@1 `, `rel="canonical" href="http://localhost:8080/equipo/jig/cambio/1"`)
	// Las pestañas del cambio que no son el resumen no se indexan.
	if b := body(anon.get(t, "/equipo/jig/cambio/1/archivos")); !strings.Contains(b, `content="noindex"`) || strings.Contains(b, "og:title") {
		t.Errorf("la pestaña de archivos de un cambio lleva noindex")
	}
	// Una página sin marcar (tronco, issues…) se queda en noindex aunque el proyecto sea público.
	if b := body(anon.get(t, "/equipo/jig/tronco")); !strings.Contains(b, `content="noindex"`) || strings.Contains(b, "og:title") {
		t.Errorf("el tronco sin marcar lleva noindex")
	}
	// El inicio y errores.
	expect(t, anon.get(t, "/ayuda/descubrir"), 200, `rel="canonical" href="http://localhost:8080/ayuda/descubrir"`, `og:type" content="website"`)
	expect(t, anon.get(t, "/"), 200, `rel="canonical" href="http://localhost:8080/"`, `og:image" content="http://localhost:8080/tarjeta.png?v=`)
	expect(t, anon.get(t, "/?q=jig"), 200, `content="noindex"`)
	expect(t, anon.get(t, "/?orden=nuevos"), 200, `href="http://localhost:8080/?orden=nuevos"`)
	expect(t, anon.get(t, "/?tema=agentes"), 200, `rel="canonical" href="http://localhost:8080/?tema=agentes"`)
	expect(t, anon.get(t, "/no-existe/nada/"), 404, `content="noindex"`)

	// Deja de ser público: sin sesión no existe y sale del mapa en la petición siguiente.
	setVis(t, e, jig, "private")
	expect(t, anon.get(t, "/equipo/jig/"), 404, `content="noindex"`)
	if m := body(anon.get(t, "/sitemap.xml")); strings.Contains(m, "/equipo/jig/") {
		t.Errorf("lo que pasa a privado sale del mapa al momento: %s", m)
	}
}

func TestSEOPerfilesYDiscusiones(t *testing.T) {
	e, jig, _ := seoEnv(t)
	setVis(t, e, jig, "public")
	e.login(t)
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET discussions_on=true WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/equipo/jig/discusiones", map[string][]string{"categoria": {"preguntas"}, "titulo": {"¿Cómo se prueba?"}, "texto": {"Quiero **correr** las pruebas de un tronco corto."}})
	if w.Code != 303 {
		t.Fatalf("abrir la discusión: %d", w.Code)
	}
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, "/equipo/jig/discusiones/1"), 200,
		`og:title" content="¿Cómo se prueba? · equipo/jig"`, `og:type" content="article"`,
		`name="description" content="Quiero correr las pruebas de un tronco corto.`, `rel="canonical" href="http://localhost:8080/equipo/jig/discusiones/1"`)
	expect(t, anon.get(t, "/equipo/jig/discusiones"), 200, `og:title" content="Discusiones de equipo/jig"`)
	if b := body(anon.get(t, "/equipo/jig/discusiones?q=tronco")); !strings.Contains(b, "noindex") {
		t.Errorf("una búsqueda dentro de discusiones no se indexa")
	}
	// Perfil público de una persona y de una organización.
	expect(t, anon.get(t, "/u/ana"), 200, `content="noindex"`) // recién creado
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE users SET created_at = now() - interval '40 days' WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, "noindex") {
		t.Errorf("con antigüedad el perfil se indexa")
	}
	expect(t, anon.get(t, "/u/ana"), 200, `og:type" content="profile"`, `og:image" content="http://localhost:8080/u/ana/tarjeta.png?v=`, `rel="canonical" href="http://localhost:8080/u/ana"`)
	if b := body(anon.get(t, "/u/ana?pestana=seguidores")); !strings.Contains(b, "noindex") {
		t.Errorf("las pestañas de un perfil no se indexan")
	}
	if b := body(e.get(t, "/u/ana")); !strings.Contains(b, "noindex") || strings.Contains(b, "og:title") {
		t.Errorf("tu propio perfil con sesión lleva noindex")
	}
	expect(t, anon.get(t, "/equipo"), 200, `og:title" content="Equipo en jighub"`, `rel="canonical" href="http://localhost:8080/equipo"`)
}

func isPNG(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("tarjeta: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatalf("no es un PNG válido: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 1200 || b.Dy() != 630 {
		t.Errorf("tamaño %v, se esperaba 1200x630", b)
	}
}

func TestSEOTarjetasEInsignia(t *testing.T) {
	e, jig, side := seoEnv(t)
	anon := &env{h: e.h, q: e.q}
	for _, p := range []string{"/equipo/jig/tarjeta.png", "/equipo/nada/tarjeta.png", "/u/nadie/tarjeta.png"} {
		if w := anon.get(t, p); w.Code != 404 {
			t.Errorf("%s en un proyecto privado o inexistente: %d", p, w.Code)
		}
	}
	setVis(t, e, jig, "public")
	setVis(t, e, side, "internal")
	if w := anon.get(t, "/equipo/lado/tarjeta.png"); w.Code != 404 {
		t.Errorf("la tarjeta de un proyecto interno es un 404: %d", w.Code)
	}

	w := anon.get(t, "/equipo/jig/tarjeta.png")
	isPNG(t, w)
	etag := w.Header().Get("ETag")
	if etag == "" || !strings.Contains(w.Header().Get("Cache-Control"), "no-cache") || !strings.HasPrefix(w.Header().Get("Cache-Control"), "public") {
		t.Errorf("caché de la tarjeta: etag=%q cc=%q", etag, w.Header().Get("Cache-Control"))
	}
	// 304 con If-None-Match.
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/tarjeta.png", nil)
	r.Header.Set("If-None-Match", etag)
	w2 := httptest.NewRecorder()
	e.h.ServeHTTP(w2, r)
	if w2.Code != http.StatusNotModified || w2.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d con %d bytes", w2.Code, w2.Body.Len())
	}
	// Un cambio de estado (un verde) renueva el ETag.
	ctx := context.Background()
	now := time.Now().Add(-3*time.Hour - 10*time.Minute).UnixMilli()
	if _, err := e.pool(t).Exec(ctx, `INSERT INTO verify_runs (project_id, run_ms, ok, scope, tip, duration_ms) VALUES ($1, $2, true, 'completo', 3, 1000)`, jig.ID, now); err != nil {
		t.Fatal(err)
	}
	e.srv.ClearCacheForTest()
	w3 := anon.get(t, "/equipo/jig/tarjeta.png")
	isPNG(t, w3)
	if w3.Header().Get("ETag") == etag {
		t.Errorf("el ETag debe cambiar cuando cambia el estado del tronco")
	}

	// Perfil: una persona visible sí, un agente sin perfil público no.
	ana, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID, Bio: "hace migraciones"})
	if err != nil {
		t.Fatal(err)
	}
	isPNG(t, anon.get(t, "/u/ana/tarjeta.png"))
	if w := anon.get(t, "/u/robot/tarjeta.png"); w.Code != 404 {
		t.Errorf("la tarjeta de un agente privado es un 404: %d", w.Code)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public=true WHERE id=$1`, bot.ID); err != nil {
		t.Fatal(err)
	}
	isPNG(t, anon.get(t, "/u/robot/tarjeta.png"))
	isPNG(t, anon.get(t, "/tarjeta.png"))
}

func TestSEORobotsYSitemap(t *testing.T) {
	e, jig, side := seoEnv(t)
	anon := &env{h: e.h, q: e.q}
	rb := expect(t, anon.get(t, "/robots.txt"), 200, "User-agent: *", "Allow: /", "Disallow: /ajustes", "Disallow: /api/", "Disallow: /oauth/", "Disallow: /entrar",
		"Disallow: /recuperar", "Disallow: /*/*/ajustes", "Sitemap: http://localhost:8080/sitemap.xml")
	if strings.Contains(rb, "Disallow: /\n") {
		t.Errorf("robots ya no cierra todo el sitio")
	}

	setVis(t, e, jig, "public")
	setVis(t, e, side, "private")
	ctx := context.Background()
	other, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: jig.OrgID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	_ = other
	e.srv.ClearCacheForTest()

	b := expect(t, anon.get(t, "/sitemap.xml"), 200, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`, "<loc>http://localhost:8080/</loc>",
		"<loc>http://localhost:8080/equipo</loc>", "<loc>http://localhost:8080/equipo/jig/</loc>", "<loc>http://localhost:8080/?tema=agentes</loc>", "<loc>http://localhost:8080/ayuda</loc>", "<loc>http://localhost:8080/ayuda/descubrir</loc>", "<lastmod>")
	for _, no := range []string{"/equipo/lado", "/equipo/secreto", "/ajustes", "<loc>http://localhost:8080/entrar"} {
		if strings.Contains(b, no) {
			t.Errorf("el sitemap solo lleva proyectos públicos: aparece %q", no)
		}
	}
	var set struct {
		URLs []struct {
			Loc     string `xml:"loc"`
			LastMod string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal([]byte(b), &set); err != nil || len(set.URLs) < 3 {
		t.Fatalf("sitemap inválido: %v %s", err, b)
	}
	for _, u := range set.URLs {
		if (strings.Contains(u.Loc, "/?tema=") || strings.HasSuffix(u.Loc, "/temas") || strings.Contains(u.Loc, "/ayuda")) && u.LastMod == "" { // temas y colecciones no guardan cuándo cambiaron: sin lastmod
			continue
		}
		if _, err := time.Parse("2006-01-02T15:04:05Z", u.LastMod); err != nil {
			t.Errorf("lastmod de %s: %q", u.Loc, u.LastMod)
		}
	}

	// Paginación: con un tope de 2 direcciones por archivo, /sitemap.xml es un índice.
	defer web.SetSitemapMax(2)()
	e.srv.ClearCacheForTest()
	b = expect(t, anon.get(t, "/sitemap.xml"), 200, "<sitemapindex", "<loc>http://localhost:8080/sitemap/1.xml</loc>", "<loc>http://localhost:8080/sitemap/2.xml</loc>")
	part := expect(t, anon.get(t, "/sitemap/1.xml"), 200, "<urlset", "<loc>http://localhost:8080/</loc>")
	if n := strings.Count(part, "<url>"); n != 2 {
		t.Errorf("el primer archivo trae %d direcciones, se esperaban 2", n)
	}
	for _, p := range []string{"/sitemap/99.xml", "/sitemap/0.xml", "/sitemap/x.xml", "/sitemap/1"} {
		if w := anon.get(t, p); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
