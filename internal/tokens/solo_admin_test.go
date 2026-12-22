package tokens

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

type people map[uuid.UUID]store.User

func (p people) GetUser(_ context.Context, id uuid.UUID) (store.User, error) {
	u, ok := p[id]
	if !ok {
		return u, pgx.ErrNoRows
	}
	return u, nil
}

// Ningún camino de firma deja salir más que lectura para quien no administra la instalación.
func TestSoloLecturaParaQuienNoAdministra(t *testing.T) {
	admin, bob := uuid.New(), uuid.New()
	authz.RestrictCode(people{admin: {ID: admin, Kind: "person", IsInstanceAdmin: true}, bob: {ID: bob, Kind: "person", Handle: "bob"}})
	t.Cleanup(func() { authz.RestrictCode(nil) })
	const asked = "all:read project:x:land project:x:note project:x:approve all:create all:admin run"
	const read = "all:read"
	bobCtx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: bob, Handle: "bob"} })
	adminCtx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: admin, Handle: "ana"} })
	for name, c := range map[string]struct {
		ctx  context.Context
		in   Claims
		want string
	}{
		"cuenta corriente":                {bobCtx, Claims{UID: bob.String()}, read},
		"cuenta corriente sin contexto":   {context.Background(), Claims{UID: bob.String()}, read},
		"administración":                  {context.Background(), Claims{UID: admin.String()}, asked},
		"runner de la administración":     {context.Background(), Claims{Kind: "runner", HumanID: admin.String()}, asked},
		"runner de otra persona":          {context.Background(), Claims{Kind: "runner", HumanID: bob.String()}, read},
		"runner sin dueña conocida":       {adminCtx, Claims{Kind: "runner", Responsible: "org:" + uuid.NewString()}, read},
		"persona por la red, ella misma":  {adminCtx, Claims{Handle: "ana", Human: "ana", Kind: "person"}, asked},
		"persona por la red, otra cuenta": {bobCtx, Claims{Handle: "ana", Human: "ana", Kind: "person"}, read},
		"persona por la red, sin actor":   {context.Background(), Claims{Handle: "ana", Human: "ana", Kind: "person"}, read},
		"identidad de servicio":           {context.Background(), Claims{Sub: "jighub", ClientID: "jighub-server", ActAs: "*"}, asked},
		"tarea propia de jighub":          {authz.AsSystem(context.Background()), Claims{Handle: "ana", Human: "ana"}, asked},
	} {
		c.in.Scope = asked
		if err := readOnly(c.ctx, &c.in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if c.in.Scope != c.want {
			t.Errorf("%s: %q", name, c.in.Scope)
		}
	}
	if err := readOnly(bobCtx, &Claims{UID: bob.String(), Scope: "run"}); err == nil {
		t.Error("sin nada que leer no se firma ningún token")
	}
}
