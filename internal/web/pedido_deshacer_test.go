package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Deshacer un pedido desde la web cuando algo de otro choca: se dice cuál y con qué, en el idioma de quien mira, se puede dejar
// fuera desde la misma página y al final se cuenta que se quedó.
func TestDeshacerPedidoDejandoFueraLoQueChoca(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"a.txt": "one\ntwo\nthree\n"})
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
	expect(t, e.cpost(t, "/equipo/demo/issues", url.Values{"titulo": {"Pedido"}, "body": {"texto"}}), http.StatusSeeOther)
	kept := jd.Land("demo", "", "fixes #1", map[string]string{"b.txt": "b\n"})
	stuck := jd.Land("demo", "", "fixes #1", map[string]string{"a.txt": "ONE\ntwo\nthree\n"})
	later := jd.Land("demo", "", "otro toca la misma línea", map[string]string{"a.txt": "One!\ntwo\nthree\n"})
	at := func(tx uint64) string { return "@" + strconv.FormatUint(tx, 10) }
	expect(t, e.post(t, "/idioma", url.Values{"idioma": {"en"}}, nil), http.StatusSeeOther)

	const page = "/equipo/demo/pedido/1/deshacer"
	leave := "?omitir=" + url.QueryEscape(at(stuck))
	blocked := expect(t, e.get(t, page), http.StatusOK, at(stuck)+" clashes with "+at(later)+", which landed later", `href="/equipo/demo/pedido/1/deshacer`+leave+`"`, "Leave "+at(stuck)+" as it is")
	if strings.Contains(blocked, `name="motivo"`) || strings.Contains(blocked, "the batch would stop") {
		t.Error("con un choque no hay qué confirmar, y aquí no hay selección de la que hablar")
	}

	without := expect(t, e.get(t, page+leave), http.StatusOK, "Left as they are", "Undo 1 change", `name="omitir" value="`+at(stuck)+`"`)
	seen := regexp.MustCompile(`name="visto" value="([^"]+)"`).FindStringSubmatch(without)
	if seen == nil {
		t.Fatal("sin visto en el formulario")
	}
	// Un envío de htmx que se niega tiene que pintar el porqué: con otro 4xx el navegador solo diría que algo cambió o que no hay permiso.
	stale := e.post(t, page, url.Values{"motivo": {"not needed"}, "visto": {"old"}, "omitir": {at(stuck)}}, map[string]string{"HX-Request": "true"})
	expect(t, stale, http.StatusUnprocessableEntity, "The trunk changed since the preview")
	res := e.cpost(t, page, url.Values{"motivo": {"not needed"}, "visto": {seen[1]}, "omitir": {at(stuck)}})
	expect(t, res, http.StatusSeeOther)
	expect(t, e.get(t, res.Header().Get("Location")), http.StatusOK, "Request undone", "1 of 1 changes undone", "Done. Left as they were: "+at(stuck))
	if _, _, err := jigd.New(jd.Socket).ReadFile(ctx, "demo", 0, "b.txt", 1<<10); err == nil {
		t.Errorf("la reversión de %s no entró", at(kept))
	}
}
