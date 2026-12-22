package accounts_test

// Un grupo SCIM que suma a una cuenta a la vez que esa cuenta se borra. El grupo tiene que tomar el cerrojo de quien recibe
// (antes que el de la organización), como el resto de lo que da acceso.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// borradoContraGrupo deja un grupo vacío y devuelve cómo sumarle a u y cómo borrar la cuenta de u.
func (e *env) borradoContraGrupo(t *testing.T, ctx context.Context, u store.User) (add, closeAccount func() error) {
	t.Helper()
	p := e.scimCorriente(t)
	g, err := e.svc.ScimCreateGroup(ctx, p, accounts.ScimGroupInput{DisplayName: ptr("Plataforma")})
	if err != nil {
		t.Fatal(err)
	}
	add = func() error {
		_, err := e.svc.ScimUpdateGroup(ctx, p, g.ID, accounts.ScimGroupInput{Add: []uuid.UUID{u.ID}})
		return err
	}
	closeAccount = func() error {
		_, err := e.svc.CloseAccount(ctx, e.caller(u), accounts.ClosingInput{Typed: u.Handle})
		return err
	}
	return add, closeAccount
}

// Quien se borra es codueña: el borrado toma también el cerrojo de la organización. Antes, ninguno de los dos muere.
func TestGrupoScimYBorradoDeUnaCoduenaNoSeAbrazan(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := e.svc.AddMember(ctx, e.caller(e.admin), e.org, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), e.org, true); err != nil {
		t.Fatal(err)
	}
	add, closeAccount := e.borradoContraGrupo(t, ctx, e.outsider)
	// El grupo se queda al guardar al miembro, ya con sus cerrojos: la clave ajena pide la fila de la cuenta. Un cerrojo de
	// toda team_members lo paraba antes, en el paso de las bajas, que aún no tiene el de la cuenta.
	hold, pid := e.retiene(t, "SELECT 1 FROM users WHERE id = $1 FOR UPDATE", e.outsider.ID)
	added, closed := make(chan error, 1), make(chan error, 1)
	go func() { added <- add() }()
	adding := e.bloqueada(t, pid, "sumar al grupo")
	go func() { closed <- closeAccount() }()
	e.bloqueada(t, adding, "borrar detrás del grupo")
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-added; err != nil {
		t.Errorf("sumar al grupo: %v", err)
	}
	if err := <-closed; err != nil {
		t.Errorf("borrar la cuenta: %v", err)
	}
	if n := e.count(t, "SELECT count(*) FROM team_members WHERE user_id = $1", e.outsider.ID); n != 0 {
		t.Error("la cuenta borrada sigue en el grupo")
	}
}

// Un grupo que llega con el borrado a medias no deja a la cuenta borrada dentro.
func TestGrupoScimNoSumaAUnaCuentaQueSeEstaBorrando(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	add, closeAccount := e.borradoContraGrupo(t, ctx, e.reader)
	// El borrado se queda al sacarla de la organización, con su cuenta ya tomada.
	hold, pid := e.retiene(t, "SELECT 1 FROM org_members WHERE user_id = $1 FOR UPDATE", e.reader.ID)
	added, closed := make(chan error, 1), make(chan error, 1)
	go func() { closed <- closeAccount() }()
	closing := e.bloqueada(t, pid, "borrar")
	go func() { added <- add() }()
	e.bloqueada(t, closing, "sumar detrás del borrado")
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Errorf("borrar la cuenta: %v", err)
	}
	if err := <-added; err != nil && accounts.KindOf(err) != accounts.KindConflict && accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("sumar al grupo: %v", err)
	}
	if n := e.count(t, "SELECT count(*) FROM team_members WHERE user_id = $1", e.reader.ID); n != 0 {
		t.Error("la cuenta borrada quedó en el grupo")
	}
}
