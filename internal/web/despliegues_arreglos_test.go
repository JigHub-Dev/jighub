package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Quien abrió un issue se entera cuando su arreglo llega al entorno, y una sola vez.
func TestAvisoDeArregloPuesto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	bus := live.NewBus()
	e.srv.SetVivo(notify.New(e.q, notify.AuthzDirectory{Q: e.q, A: authz.New(e.q)}, bus), bus, nil)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &carla.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}

	const base = "/equipo/jig"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.cpost(t, base+path, form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool(t).Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	deploy := func(tx string) {
		post("/entornos/produccion/desplegar", url.Values{"cambio": {tx}})
		var id uuid.UUID
		if err := e.pool(t).QueryRow(ctx, "SELECT id FROM deployments WHERE tx = $1", tx).Scan(&id); err != nil {
			t.Fatal(err)
		}
		post("/despliegues/"+id.String()+"/estado", url.Values{"estado": {"correcto"}})
	}
	post("/issues", url.Values{"titulo": {"Falla"}, "body": {"texto"}})
	post("/ajustes/entornos", url.Values{"nombre": {"produccion"}, "nuevo": {"1"}})
	deploy("1")
	exec("UPDATE issues SET author_id = $1, state = 'closed', close_reason = 'resolved' WHERE project_id = $2 AND number = 1", carla.ID, p.ID)
	exec("INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state) VALUES ($1, $1, 1, 2, 'fixes', 'closed')", p.ID)
	deploy("2")

	var n int
	if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'despliegue'", carla.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("avisos a quien abrió el issue: %d", n)
	}
}
