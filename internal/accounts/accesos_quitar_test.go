package accounts_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Quitar el acceso a mano, o salirse, corta lo mismo que dejarlo caducar.
func TestQuitarElAccesoAManoCortaLoMismo(t *testing.T) {
	quitar := func(e *env, t *testing.T, u store.User) error {
		return e.svc.RemoveProjectRole(context.Background(), e.caller(e.owner), e.proj, e.rolDirecto(t, u.Handle))
	}
	salir := func(e *env, _ *testing.T, u store.User) error {
		return e.svc.LeaveProject(context.Background(), e.caller(u), e.proj)
	}
	vencido := func(e *env, t *testing.T, u store.User) error {
		id := e.accesoID(t, u)
		e.vence(t, u, e.proj) // nadie lo ha retirado todavía
		return e.svc.RemoveProjectRole(context.Background(), e.caller(e.owner), e.proj, id)
	}
	for name, c := range map[string]struct {
		fuera bool // solo tenía este proyecto: se le corta todo lo de la organización
		quita func(*env, *testing.T, store.User) error
	}{
		"de fuera, quitado":        {true, quitar},
		"de fuera, se sale":        {true, salir},
		"de fuera, ya vencido":     {true, vencido},
		"miembro, quitado":         {false, quitar},
		"miembro, se sale":         {false, salir},
		"miembro, quitado vencido": {false, vencido},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			u := e.reader
			if c.fuera {
				u = e.outsider
			}
			a := e.apoyado(t, u)
			if c.fuera {
				e.exec(t, "DELETE FROM project_roles WHERE project_id = $1", a.otro.ID)
			}
			if err := c.quita(e, t, u); err != nil {
				t.Fatal(err)
			}
			e.cortado(t, a)
			r, err := e.q.GetRunner(ctx, a.runner)
			if err != nil || r.RevokedAt.Valid != c.fuera {
				t.Errorf("runner revocado = %v, quería %v (%v)", r.RevokedAt.Valid, c.fuera, err)
			}
			want := []uuid.UUID(nil)
			if c.fuera {
				want = []uuid.UUID{a.runner}
			}
			if !slices.Equal(a.revocados, want) {
				t.Errorf("aviso a jigd: %v, quería %v", a.revocados, want)
			}
		})
	}
}
