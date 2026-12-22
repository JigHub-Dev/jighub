package accounts_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"jighub/internal/authz"
)

// Lo que jig confirma al momento no queda pendiente; lo que no contesta sí, sin salir de los tokens.
func TestElAltaPrivadaSeConfirmaAlMomento(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &fakeSink{}
	e.svc.Sink = sink
	if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "limpio", "Limpio", "", "limpio", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	if e.svc.ClosePending(ctx, "limpio") {
		t.Fatal("jig lo confirmó: no queda pendiente")
	}
	p, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "equipo", "Equipo", "", "equipo", authz.VisInternal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), p, authz.VisPrivate); err != nil || e.svc.ClosePending(ctx, "equipo") {
		t.Fatalf("interno→privado con jig al día: %v", err)
	}
	sink.fail = errors.New("jigd caído")
	if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "mudo", "Mudo", "", "mudo", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	cut, err := e.q.ListCutoffCloses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !e.svc.ClosePending(ctx, "mudo") || slices.Contains(cut, "mudo") {
		t.Fatalf("sin respuesta: se avisa, sin sacarlo de los tokens: %v", cut)
	}
}
