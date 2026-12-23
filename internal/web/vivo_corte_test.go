package web_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/live"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Lo que llega de jig (por el flujo que sea) acaba en el Bus. Quien deja de poder ver el proyecto, por un cambio de visibilidad o
// de miembros, no recibe nada más por un flujo que ya tenía abierto: el permiso se vuelve a mirar cada 5 s (liveRecheck).
func TestOpenStreamsStopWhenAccessIsLost(t *testing.T) {
	e := newSSEEnv(t)
	if d := web.LiveRecheckForTest(e.srv); d > 5*time.Second {
		t.Fatalf("el permiso de un flujo abierto se vuelve a mirar cada %v", d)
	}
	web.SetLiveRecheck(e.srv, 100*time.Millisecond)
	ctx := context.Background()
	ana := mustUser(t, e.env, "ana")
	visible := e.ajeno(t, "visibilidad") // ana lo ve solo por ser público y lo sigue
	miembro := e.ajeno(t, "miembros")    // ana lo ve solo por su rol
	if err := e.q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: ana.ID, ProjectID: visible.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	private := func(p store.Project) {
		if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
			t.Fatal(err)
		}
	}
	private(miembro)
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: miembro.OrgID, ProjectID: miembro.ID, UserID: &ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}

	bandeja := e.abre(t, "/para-mirar/eventos", nil)
	proyecto := e.abre(t, "/otra/miembros/eventos", nil)
	bandeja.hasta(t, "retry: 3000", time.Second)
	proyecto.hasta(t, "retry: 3000", time.Second)
	e.bus.Send(live.Signal{Project: visible.ID, Kind: "estado", Tx: 1})
	bandeja.hasta(t, `"tx":1`, time.Second)
	e.bus.Send(live.Signal{Project: miembro.ID, Kind: "estado", Tx: 2})
	bandeja.hasta(t, `"tx":2`, time.Second)
	proyecto.hasta(t, `"tx":2`, time.Second)

	private(visible)
	rows, err := e.q.ListProjectRoles(ctx, miembro.ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("roles: %v %v", rows, err)
	}
	if _, err := e.q.DeleteProjectRole(ctx, store.DeleteProjectRoleParams{ID: rows[0].ID, ProjectID: miembro.ID}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // el doble de lo que vale una respuesta guardada
	e.bus.Send(live.Signal{Project: visible.ID, Kind: "estado", Tx: 3})
	e.bus.Send(live.Signal{Project: miembro.ID, Kind: "estado", Tx: 4})
	for nombre, f := range map[string]*flujo{"bandeja": bandeja, "proyecto": proyecto} {
		fin := time.After(500 * time.Millisecond)
		for abierto := true; abierto; {
			select {
			case l, ok := <-f.lines:
				if !ok {
					abierto = false // el flujo del proyecto se cierra
				} else if l != "" && l[0] != ':' {
					t.Fatalf("%s: llegó %q sin tener ya acceso", nombre, l)
				}
			case <-fin:
				abierto = false
			}
		}
	}
}
