package web_test

import (
	"context"
	"net/url"
	"testing"

	"jighub/internal/jobs"
	"jighub/internal/store"
)

type colasFijas struct{ reintentos int }

func (c *colasFijas) Queues(context.Context) ([]jobs.QueueCount, error) {
	return []jobs.QueueCount{{Queue: "default", State: "discarded", Jobs: 2}}, nil
}
func (c *colasFijas) Discarded(context.Context, string, int) ([]jobs.Discarded, error) {
	return []jobs.Discarded{{ID: 7, Kind: "correo", Attempts: 3, Error: "no-debe-salir"}}, nil
}
func (c *colasFijas) Retry(context.Context, string) (int, int, error) {
	c.reintentos++
	return 2, 0, nil
}

func TestTrabajosDeFondoSoloParaQuienAdministra(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	colas := &colasFijas{}
	e.srv.SetJobsControl(colas)
	if res := e.post(t, "/admin/trabajos/reintentar", url.Values{}, nil); res.Code != 404 || colas.reintentos != 0 {
		t.Fatalf("sin administrar: %d, reintentos %d", res.Code, colas.reintentos)
	}
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/admin/trabajos"), 200, "7  correo, 3 intentos")
	expect(t, e.post(t, "/admin/trabajos/reintentar", url.Values{}, nil), 200, "puestos otra vez en la cola: 2")
}
