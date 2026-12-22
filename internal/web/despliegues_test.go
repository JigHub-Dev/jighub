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

// El aviso de una vuelta atrás va a las personas elegidas del entorno que siguen en el proyecto: en uno público, quien salió
// sigue pudiendo leerlo y le llegaría igual.
func TestAvisoDeVueltaAtrasSoloAQuienSigue(t *testing.T) {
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
	if _, err := e.pool(t).Exec(ctx, "UPDATE projects SET visibility = 'public' WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}
	member := func(handle string) uuid.UUID {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	stays, leaves := member("carla"), member("beto")

	const base = "/equipo/jig"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.cpost(t, base+path, form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	post("/ajustes/entornos", url.Values{"nombre": {"produccion"}, "quien": {"elegidas"}, "personas": {"ana carla beto"}, "nuevo": {"1"}})
	for _, tx := range []string{"1", "2"} {
		post("/entornos/produccion/desplegar", url.Values{"cambio": {tx}})
		var id uuid.UUID
		if err := e.pool(t).QueryRow(ctx, "SELECT id FROM deployments WHERE tx = $1", tx).Scan(&id); err != nil {
			t.Fatal(err)
		}
		post("/despliegues/"+id.String()+"/estado", url.Values{"estado": {"correcto"}})
	}
	if _, err := e.pool(t).Exec(ctx, "DELETE FROM project_roles WHERE user_id = $1", leaves); err != nil {
		t.Fatal(err)
	}
	post("/entornos/produccion/volver", url.Values{})

	count := func(user uuid.UUID) (n int) {
		if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'despliegue'", user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(stays); n != 1 {
		t.Errorf("a quien sigue no le llegó el aviso: %d", n)
	}
	if n := count(leaves); n != 0 {
		t.Errorf("a quien salió del proyecto le llegó el aviso: %d", n)
	}
}
