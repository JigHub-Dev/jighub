package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Contra un jigd real: marcar un proyecto como plantilla desde sus ajustes y crear otro a partir de él.
func TestPantallasDePlantillaDeProyecto(t *testing.T) {
	jd := jigdtest.Start(t)
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	client := jigd.New(jd.Socket)
	srv, err := web.New(ctx, cfg, pool, client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	sessions, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: sessions, q: q, pl: pool}
	e.login(t)
	svc, err := onboarding.New(pool, client, authz.New(q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.Enqueue = func(context.Context, pgx.Tx, uuid.UUID) error { return nil }
	srv.SetOnboarding(svc)

	if w := e.cpost(t, "/nuevo", url.Values{"org": {"equipo"}, "nombre": {"molde"}, "visibilidad": {"private"}, "readme": {"1"}}); w.Code != 303 {
		t.Fatalf("crear el molde: %d %s", w.Code, body(w))
	}
	if b := body(e.get(t, "/nuevo/plantilla")); strings.Contains(b, `value="equipo/molde"`) {
		t.Error("sale en la lista sin estar marcado")
	}
	if w := e.cpost(t, "/equipo/molde/ajustes/plantilla", url.Values{"accion": {"marcar"}}); w.Code != 303 {
		t.Fatalf("marcar: %d %s", w.Code, body(w))
	}
	mustContain(t, "ajustes", body(e.get(t, "/equipo/molde/ajustes/avanzado")), "Este proyecto es una plantilla.", "/nuevo/plantilla?desde=equipo/molde")
	mustContain(t, "formulario", body(e.get(t, "/nuevo/plantilla?desde=equipo/molde")), `value="equipo/molde"`)

	w := e.cpost(t, "/nuevo/plantilla", url.Values{"org": {"equipo"}, "desde": {"equipo/no-existe"}, "nombre": {"copia"}, "visibilidad": {"private"}})
	if b := body(w); w.Code != 404 || !strings.Contains(b, "no existe o no puedes leerla") {
		t.Fatalf("plantilla que no existe: %d", w.Code)
	}
	w = e.cpost(t, "/nuevo/plantilla", url.Values{"org": {"equipo"}, "desde": {"equipo/molde"}, "nombre": {"copia"}, "visibilidad": {"private"}})
	if w.Code != 303 || w.Header().Get("Location") != "/equipo/copia/primeros-pasos?nuevo=1" {
		t.Fatalf("crear: %d %q %s", w.Code, w.Header().Get("Location"), body(w))
	}
	if _, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "copia"}); err != nil {
		t.Fatal(err)
	}
}
