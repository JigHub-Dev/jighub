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

// Inicio, entero y lo que refresca solo, lee la base en pocas idas, y ni ellas ni las consultas crecen con los proyectos.
func TestInicioLeeEnPocasIdas(t *testing.T) {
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
	// Un cambio entrado en cada proyecto: así la página entera tiene pedidos que armar en todos.
	entran := func() {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
			SELECT id, 1, 0, 'land', 'robot', 'ana', 'motivo', 'Una tarea', 'f', 1, false, now() FROM projects ON CONFLICT DO NOTHING`)
	}
	entran()
	measure := func(path string) (int, int) {
		if page := expect(t, e.get(t, path), http.StatusOK); path == "/" && !strings.Contains(page, "/pedido-auto/1") {
			t.Fatal("la página entera no trae los pedidos")
		}
		count.Tomar("")
		before := count.Idas()
		expect(t, e.get(t, path), http.StatusOK)
		idas := count.Idas() - before
		asked := count.Tomar("")
		var names []string
		for _, q := range asked {
			name, _, _ := strings.Cut(q, "\n")
			names = append(names, name)
		}
		t.Logf("%s: %d consultas, %d idas\n%s", path, len(asked), idas, strings.Join(names, "\n"))
		return len(asked), idas
	}
	few, _ := measure("/?trozo=arriba")
	if _, idas := measure("/"); idas > 10 {
		t.Errorf("la página entera: %d idas; no pasan de 10", idas)
	}
	crecer(t, e, 2, 40)
	entran()
	if many, idas := measure("/?trozo=arriba"); many > few || idas > 5 {
		t.Errorf("con 39 proyectos más: %d consultas (eran %d) en %d idas; no deben crecer, y las idas no pasan de 5", many, few, idas)
	}
	// La página entera sí pide la lista de pedidos de cada proyecto propio (hasta diez), pero todas a la vez.
	if _, idas := measure("/"); idas > 10 {
		t.Errorf("la página entera con 39 proyectos más: %d idas; no pasan de 10", idas)
	}
}
