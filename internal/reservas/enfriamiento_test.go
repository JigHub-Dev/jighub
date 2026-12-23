package reservas_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/quota"
	"jighub/internal/reservas"
	"jighub/internal/store"
)

// El nombre de jig de un proyecto recién borrado espera a que caduquen sus tokens: solo si el borrado quedó marcado, sin
// distinguir mayúsculas (jig no las distingue) y en cualquier organización.
func TestElNombreRecienBorradoEspera(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	org, err := store.New(pool).CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	borrado := func(name string, minutes int, detail string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO audit_events (action, resource_kind, resource_id, at, detail)
VALUES ('project.deleted', 'project', $1::text, now() - make_interval(mins => $2::int), jsonb_build_object('jigd', $1::text) || $3::jsonb)`, name, minutes, detail); err != nil {
			t.Fatal(err)
		}
	}
	const marcado = `{"` + reservas.CoolingDetail + `": true}`
	borrado("Recien", 1, marcado)
	borrado("viejo", 7, marcado)
	borrado("socket", 1, `{}`)
	for name, cooling := range map[string]bool{"recien": true, "viejo": false, "socket": false, "otro": false} {
		res, err := reservas.Take(ctx, pool, quota.New(pool, true), reservas.Request{Org: org.ID, Slug: name, JigdProject: name})
		switch {
		case cooling && !errors.Is(err, reservas.ErrCooling):
			t.Errorf("%s: debía esperar: %v", name, err)
		case !cooling && err != nil:
			t.Errorf("%s: no debía esperar: %v", name, err)
		case !cooling:
			reservas.Release(ctx, pool, res)
		}
	}
}
