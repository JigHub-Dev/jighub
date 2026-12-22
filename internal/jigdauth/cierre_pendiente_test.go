package jigdauth

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Con un proyecto ya privado en jighub y todavía sin cerrar en jig, el emisor solo deja escribir a quien conserva el rol: ni a
// quien nunca fue miembro (lo leía por ser público) ni a quien lo perdió al cerrarse (su rol era el de la organización).
func TestEmisorConCierrePendiente(t *testing.T) {
	e := newIssuerEnv(t)
	ctx := context.Background()
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.mio.OrgID, UserID: e.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	ask := func(u store.User, class string) error {
		_, err := e.ask(t, as(authz.ActorOf(u)), jigd.TokenRequest{Handle: u.Handle, Scope: "project:mio:" + class})
		return err
	}
	if err := ask(e.beto, "land"); err != nil {
		t.Fatalf("con el proyecto público, el rol de la organización deja entrar: %v", err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: e.mio.ID, Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
	if pending, err := e.q.IsClosePending(ctx, "mio"); err != nil || !pending {
		t.Fatalf("el cierre no quedó pendiente: %v %v", pending, err)
	}
	outsider, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nadie", DisplayName: "nadie"})
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"land", "trunk", "approve", "admin"} {
		for _, u := range []store.User{e.beto, outsider} {
			if ask(u, class) == nil {
				t.Errorf("%s recibió %s de un proyecto privado sin ser miembro", u.Handle, class)
			}
		}
		if err := ask(e.mara, class); err != nil {
			t.Errorf("mara conserva su rol y no recibió %s: %v", class, err)
		}
	}
	if err := ask(e.ana, "land"); err != nil {
		t.Errorf("ana conserva su rol y no recibió land: %v", err)
	}
}

// En duda (el proyecto de jig se volvió a crear por fuera) nadie recibe un token para escribir, tampoco su dueño.
func TestEmisorConProyectoEnDuda(t *testing.T) {
	e := newIssuerEnv(t)
	n, err := e.q.HoldProject(context.Background(), store.HoldProjectParams{ID: e.mio.ID, JigdProject: "mio", SeenMs: 1})
	if err != nil || n != 1 {
		t.Fatalf("dejar en duda: %d %v", n, err)
	}
	for _, class := range []string{"land", "trunk", "approve", "admin"} {
		if _, err := e.ask(t, as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:mio:" + class}); err == nil {
			t.Errorf("mara recibió %s de un proyecto en duda", class)
		}
	}
}
