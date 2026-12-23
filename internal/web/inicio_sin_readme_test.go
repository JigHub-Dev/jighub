package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Con un jigd de usar y tirar: sin README la raíz es el código y no hay pestaña Inicio; al entrar un README vuelve la
// portada y al borrarlo se va otra vez. Sin ningún archivo salen los primeros pasos.
func TestPortadaSegunHayaREADME(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"main.go": "package main\n"})
	jd.Create("vacio", map[string]string{})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}
	owner := e.cookie

	const add = "Añade un README para presentar el proyecto"
	tabInicio := func(b string) bool { return strings.Contains(b, `<span data-t="Inicio">`) }
	sinREADME := func(when string) {
		t.Helper()
		b := expect(t, e.get(t, "/equipo/demo/"), 200, `class="caja cod-lista"`, "cod-barra", "cod-cab", "Acerca de", "main.go", add,
			`href="/equipo/demo/crear/?readme=1"`, `href="/equipo/demo/"`)
		if tabInicio(b) || strings.Contains(b, "Falta el README") || strings.Contains(b, `href="/equipo/demo/arbol/"`) {
			t.Errorf("%s: sin Inicio y con Código en la raíz", when)
		}
		if w := e.get(t, "/equipo/demo/arbol/"); w.Code != http.StatusFound || w.Header().Get("Location") != "/equipo/demo/" {
			t.Errorf("%s: /arbol/ lleva a la raíz, dio %d %s", when, w.Code, w.Header().Get("Location"))
		}
		expect(t, e.get(t, "/equipo/demo/arbol/@1"), 200, `class="caja cod-lista"`)
		e.cookie = nil
		if b := expect(t, e.get(t, "/equipo/demo/"), 200, `class="caja cod-lista"`, `rel="canonical" href="http://localhost:8080/equipo/demo/"`); strings.Contains(b, add) {
			t.Errorf("%s: quien no puede editar no ve la línea", when)
		}
		e.cookie = owner
	}

	sinREADME("al empezar")
	if b := body(e.get(t, "/equipo/demo/crear/?readme=1")); !strings.Contains(b, `value="README.md"`) || !strings.Contains(b, `name="plantilla" value="biblioteca"`) || strings.Contains(b, `data-plantillas hidden`) {
		t.Error("el editor abre con README.md y las plantillas a elegir")
	}

	jd.Land("demo", "", "entra el README", map[string]string{"README.md": "# Demo\n\nPresentación.\n"})
	e.srv.AdvanceCacheForTest(3200 * time.Millisecond) // el estado del tronco se reutiliza 3 s
	b := expect(t, e.get(t, "/equipo/demo/"), 200, "Presentación.", `class="inicio-readme"`, `href="/equipo/demo/arbol/"`)
	if !tabInicio(b) || strings.Contains(b, "cod-barra") || strings.Contains(b, add) {
		t.Error("con README vuelve Inicio")
	}
	expect(t, e.get(t, "/equipo/demo/arbol/"), 200, `class="caja cod-lista"`)

	jd.Delete("demo", "quita el README", "README.md")
	e.srv.AdvanceCacheForTest(3200 * time.Millisecond)
	sinREADME("al borrarlo")

	empty := expect(t, e.get(t, "/equipo/vacio/"), 200, "Primeros pasos en vacio")
	if tabInicio(empty) {
		t.Error("un proyecto vacío no tiene Inicio")
	}

	// Sin archivos, los primeros pasos enseñan las fijadas y los anuncios como el inicio; con archivos, no.
	for _, p := range []string{"vacio", "demo"} {
		expect(t, e.cpost(t, "/equipo/"+p+"/discusiones", url.Values{"categoria": {"general"}, "titulo": {"charla fijada"}, "texto": {"texto"}}), 303)
		expect(t, e.cpost(t, "/equipo/"+p+"/discusiones/1/estado", url.Values{"accion": {"fijar"}}), 303)
	}
	expect(t, e.get(t, "/equipo/vacio/"), 200, "inicio-avisos", "charla fijada", `href="/equipo/vacio/discusiones/1"`)
	expect(t, e.get(t, "/equipo/vacio/primeros-pasos"), 200, "inicio-avisos")
	if b := expect(t, e.get(t, "/equipo/demo/primeros-pasos"), 200); strings.Contains(b, "inicio-avisos") {
		t.Error("con archivos, los primeros pasos no repiten los avisos del inicio")
	}
}
