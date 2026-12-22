package jigd

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/scope"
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

// Con la restricción, el cliente no deja salir ni una escritura sin saber que detrás está la administración.
func TestLaPuertaDelClienteNaceCerrada(t *testing.T) {
	admin, bob, bot, orgBot := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	org := uuid.New()
	authz.RestrictCode(people{
		admin:  {ID: admin, Kind: "person", IsInstanceAdmin: true},
		bob:    {ID: bob, Kind: "person"},
		bot:    {ID: bot, Kind: "agent", ResponsibleUserID: &admin},
		orgBot: {ID: orgBot, Kind: "agent", ResponsibleOrgID: &org, IsInstanceAdmin: true},
	})
	t.Cleanup(func() { authz.RestrictCode(nil) })
	c := New(filepath.Join(t.TempDir(), "no-hay-jigd"))
	as := func(id uuid.UUID) context.Context {
		return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
	}
	closed := func(ctx context.Context, op string, args map[string]any) bool {
		var je *Error
		err := c.Call(ctx, op, args, nil) // sin jigd detrás, lo que pasa la puerta falla al conectar
		return errors.As(err, &je) && je.Code == "Forbidden"
	}
	writes := []string{"project_create", "git_import", "project_delete", "project_copy", "git_push", "approve", "reject",
		"verify_cancel", "cuts_resolve", "graft", "land", "note", "mark_create", "mark_move", "mark_delete", "trunk_create", "trunk_close",
		"una_operacion_que_todavia_no_existe"}
	for _, op := range writes {
		for name, ctx := range map[string]context.Context{"sin actor": context.Background(), "cuenta corriente": as(bob), "agente de organización": as(orgBot), "cuenta que no existe": as(uuid.New())} {
			if !closed(ctx, op, nil) {
				t.Errorf("%s pasó %s", op, name)
			}
		}
		for name, ctx := range map[string]context.Context{"la administración": as(admin), "su agente": as(bot), "una tarea de jighub": authz.AsSystem(context.Background())} {
			if closed(ctx, op, nil) {
				t.Errorf("%s no pasó para %s", op, name)
			}
		}
	}
	for op, args := range map[string]map[string]any{"log": nil, "runner_revoke": nil, "project_access": {"public": false}} {
		if closed(context.Background(), op, args) {
			t.Errorf("%s no añade ni ejecuta nada: tiene que pasar", op)
		}
	}
	if !closed(as(bob), "project_access", map[string]any{"public": true}) {
		t.Error("abrir un proyecto a cualquiera es cosa de la administración")
	}
}

// Toda operación que jighub sabe enviar y no es solo leer tiene que estar detrás de la puerta: una nueva nace cerrada.
func TestLaPuertaCubreTodaOperacionConocida(t *testing.T) {
	authz.RestrictCode(people{})
	t.Cleanup(func() { authz.RestrictCode(nil) })
	// Las que pasan escribiendo solo quitan o las decide jighub.
	// De la cola de tareas, preguntar (`job_status`, que se firma con la clase `jobs`) y cortar (`job_cancel`) no ejecutan nada;
	// encolar (`job_submit`) sí queda detrás de la puerta.
	passes := map[string]bool{"runner_revoke": true, "project_quota": true, "project_access": true,
		"job_status": true, "job_cancel": true}
	for op, s := range opScopes {
		if !readOnlyOps[op] && !writeOps[op] {
			continue // jighub todavía no la envía; el día que se registre entra en esta comprobación
		}
		reads := s.class == scope.Read && s.also == ""
		if got := admit(context.Background(), op, nil) == nil; got != (reads || passes[op]) {
			t.Errorf("%s: pasa sin actor = %v", op, got)
		}
	}
}

type unreadable struct{}

func (unreadable) GetUser(context.Context, uuid.UUID) (store.User, error) {
	return store.User{}, errors.New("la base no contesta")
}

// Ataque al revés: la base falla un momento. La puerta sigue cerrada, pero no con un Forbidden, que hay trabajos que dan por
// definitivo.
func TestLaPuertaNoConfundeUnFalloConUnNo(t *testing.T) {
	authz.RestrictCode(unreadable{})
	t.Cleanup(func() { authz.RestrictCode(nil) })
	ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	err := admit(ctx, "land", nil)
	var je *Error
	if !errors.Is(err, ErrUnavailable) || errors.As(err, &je) {
		t.Fatalf("un fallo de lectura: %v", err)
	}
	if reach, err := authz.CheckReachJigd(ctx, authz.Actor{ID: uuid.New()}); reach || err == nil {
		t.Errorf("no pude comprobarlo: %v %v", reach, err)
	}
}
