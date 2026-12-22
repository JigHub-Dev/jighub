package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Desde jig `@194`, `cuts` pide alcance global: con el permiso de una persona se niega. La página y el enjambre abren igual y lo
// dicen; marcar como resuelto tampoco acaba en 403 ni en 500.
func TestCutsRefusedByJigStillOpensThePages(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("jig", map[string]string{"a.txt": "a\n"})
	refuse := func() any { return &jigd.Error{Code: "Forbidden", Message: "hace falta el alcance all:read"} }
	socket := dobleRespuestas(t, jd.Socket, map[string]func() any{"cuts": refuse, "cuts_resolve": refuse})

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	w := e.get(t, "/equipo/jig/enjambre/tropiezos")
	b := body(w)
	if w.Code != http.StatusOK {
		t.Fatalf("tropiezos: %d %s", w.Code, b)
	}
	mustContain(t, "tropiezos", b, "Los tropiezos no están disponibles")
	mustNotContain(t, "tropiezos", b, "alcance", "all:read")
	if w := e.get(t, "/equipo/jig/enjambre"); w.Code != http.StatusOK {
		t.Fatalf("enjambre: %d", w.Code)
	}
	if w := e.post(t, "/equipo/jig/enjambre/tropiezos/abc/resuelto", url.Values{"tx": {"1"}}, nil); w.Code >= http.StatusBadRequest && w.Code != http.StatusNotFound {
		t.Fatalf("resolver: %d %s", w.Code, body(w))
	}
}
