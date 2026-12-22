package jigdauth

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// La fila en duda no recibe token.
func TestUnProyectoEnDudaNoRecibeToken(t *testing.T) {
	e := newIssuerEnv(t)
	req := jigd.TokenRequest{Handle: "mara", Scope: "project:mio:land"}
	ctx := as(authz.ActorOf(e.mara))
	if _, err := e.ask(t, ctx, req); err != nil {
		t.Fatalf("antes: %v", err)
	}
	if _, err := e.q.HoldProject(context.Background(), store.HoldProjectParams{ID: e.mio.ID, JigdProject: "mio", SeenMs: 5}); err != nil {
		t.Fatal(err)
	}
	if c, err := e.ask(t, ctx, req); err == nil {
		t.Fatalf("token para un proyecto recreado: %+v", c)
	}
}

// `project_id` va en el token solo si jig dio el identificador, y como mapa de nombre a identificador.
func TestElTokenAtaElProyectoSoloSiJigDaSuIdentificador(t *testing.T) {
	e := newIssuerEnv(t)
	req := jigd.TokenRequest{Handle: "mara", Scope: "project:mio:land"}
	ctx := as(authz.ActorOf(e.mara))
	c, err := e.ask(t, ctx, req)
	if err != nil || c.ProjectID != nil {
		t.Fatalf("sin identificador: %v %v", c.ProjectID, err)
	}
	if err := e.q.SetProjectJigdCreated(context.Background(), store.SetProjectJigdCreatedParams{ID: e.mio.ID, ProjectID: "1c0d"}); err != nil {
		t.Fatal(err)
	}
	if c, err = e.ask(t, ctx, req); err != nil || len(c.ProjectID) != 1 || c.ProjectID["mio"] != "1c0d" {
		t.Fatalf("con identificador: %v %v", c.ProjectID, err)
	}
}

// Una fila desligada tampoco: su nombre ya no es de jig.
func TestUnaFilaDesligadaNoRecibeToken(t *testing.T) {
	e := newIssuerEnv(t)
	ctx := context.Background()
	if _, err := e.q.HoldProject(ctx, store.HoldProjectParams{ID: e.mio.ID, JigdProject: "mio", SeenMs: 5}); err != nil {
		t.Fatal(err)
	}
	name := "reemplazado-" + e.mio.ID.String()
	if _, err := e.q.UnlinkProject(ctx, store.UnlinkProjectParams{ID: e.mio.ID, OldName: "mio", NewName: name}); err != nil {
		t.Fatal(err)
	}
	if c, err := e.ask(t, as(authz.ActorOf(e.mara)), jigd.TokenRequest{Handle: "mara", Scope: "project:" + name + ":land"}); err == nil {
		t.Fatalf("token para una fila desligada: %+v", c)
	}
}
