package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/web"
)

// Lo que Inicio refresca solo lee la base en pocas idas, y ni ellas ni las consultas crecen con los proyectos.
func TestInicioSeRefrescaEnPocasIdas(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	pool, count := dbtest.Contado(t, e.pool(t))
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	e.h = srv.Handler()
	crecer(t, e, 1, 1)
	measure := func() (int, int) {
		expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK)
		count.Tomar("")
		before := count.Idas()
		expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK)
		idas := count.Idas() - before
		asked := count.Tomar("")
		var names []string
		for _, q := range asked {
			name, _, _ := strings.Cut(q, "\n")
			names = append(names, name)
		}
		t.Logf("%d consultas, %d idas\n%s", len(asked), idas, strings.Join(names, "\n"))
		return len(asked), idas
	}
	few, _ := measure()
	crecer(t, e, 2, 40)
	many, idas := measure()
	if many > few || idas > 25 {
		t.Errorf("con 39 proyectos más: %d consultas (eran %d) en %d idas; no deben crecer, y las idas no pasan de 25", many, few, idas)
	}
}
