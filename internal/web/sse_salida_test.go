package web_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Ataque: quien sale deja abierta la pestaña de un proyecto privado y sigue viendo pasar lo que ocurre.
func TestSSEDeQuienSaleSeCorta(t *testing.T) {
	e := newSSEEnv(t)
	web.SetLiveRecheck(e.srv, time.Nanosecond)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: e.proj.ID, Visibility: "private"})
	must(err)
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "visita", DisplayName: "visita"})
	must(err)
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.proj.OrgID, ProjectID: e.proj.ID, UserID: &u.ID, Role: "reader"}))
	e.cookie = e.loginAs(t, u.Handle)
	f := e.abre(t, "/equipo/jig/eventos", nil)
	f.hasta(t, "retry: 3000", 2*time.Second)

	roles, err := e.q.ListProjectRoles(ctx, e.proj.ID)
	must(err)
	for _, r := range roles {
		if r.UserID != nil && *r.UserID == u.ID {
			_, err := e.q.DeleteProjectRole(ctx, store.DeleteProjectRoleParams{ID: r.ID, ProjectID: e.proj.ID})
			must(err)
		}
	}
	_, err = e.hub.Publish(ctx, notify.Event{Project: e.proj, Kind: notify.KindLand, Tx: 9, Actor: "ana", Title: "después de salir", Key: "land:9"})
	must(err)
	for {
		select {
		case l, open := <-f.lines:
			if !open {
				return // se cortó sin entregar nada
			}
			if l != "" && l[0] == 'd' {
				t.Fatalf("siguió recibiendo señales: %q", l)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("el flujo sigue abierto")
		}
	}
}
