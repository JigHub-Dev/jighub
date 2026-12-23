package issues_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func TestTiposDeIssue(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	org := e.cp.OrgID

	all, err := e.svc.Types(ctx, org)
	if err != nil || len(all) != 3 {
		t.Fatalf("de fábrica: %+v %v", all, err)
	}
	for _, name := range []string{"issue", "Idea", "ninguno"} {
		if _, err := e.svc.CreateType(ctx, org, name, "6b7280"); !errors.Is(err, issues.ErrTypeReserved) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.svc.CreateType(ctx, org, "error", "6b7280"); !errors.Is(err, issues.ErrTypeTaken) {
		t.Errorf("repetido: %v", err)
	}
	for i := len(all); i < issues.MaxTypes; i++ {
		if _, err := e.svc.CreateType(ctx, org, fmt.Sprintf("Extra %d", i), "6b7280"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.CreateType(ctx, org, "Uno más", "6b7280"); !errors.Is(err, issues.ErrTypeLimit) {
		t.Errorf("tope: %v", err)
	}

	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Uno"}); err != nil {
		t.Fatal(err)
	}
	// Un tipo de otra organización no vale ni conociendo su identificador.
	other, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := e.svc.CreateType(ctx, other.ID, "Ajeno", "6b7280")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Colado", TypeID: &foreign.ID}); !errors.Is(err, issues.ErrType) {
		t.Errorf("tipo ajeno al abrir: %v", err)
	}
	if err := e.svc.SetType(ctx, e.cp, 1, ana, "Ajeno"); !errors.Is(err, issues.ErrType) {
		t.Errorf("tipo ajeno por nombre: %v", err)
	}

	if err := e.svc.SetType(ctx, e.cp, 1, ana, "error"); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Load(ctx, e.cp, 1)
	if err != nil || got.Type != "Error" {
		t.Fatalf("puesto: %+v %v", got, err)
	}
	found, _, err := e.svc.ProjectPage(ctx, e.cp, issues.ParseQuery("tipo:error"), 0, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("tipo:error: %d %v", len(found), err)
	}

	// Borrar el tipo deja el issue sin tipo.
	if err := e.svc.DeleteType(ctx, org, authz.Actor{ID: uuid.New(), Kind: "person"}, *got.TypeID); err != nil {
		t.Fatal(err)
	}
	got, err = e.svc.Load(ctx, e.cp, 1)
	if err != nil || got.Type != "" || got.TypeID != nil {
		t.Fatalf("tras borrar: %+v %v", got, err)
	}
}

func TestBusquedaPorTipoYClase(t *testing.T) {
	// Los filtros guardados antes de los tipos de la organización: se leen y se vuelven a escribir igual.
	for _, kind := range []string{"issue", "pregunta", "idea"} {
		saved := "tipo:" + kind
		if q := issues.ParseQuery(saved); q.Kind != kind || q.TypeName != "" || q.String() != saved {
			t.Errorf("%s ya no es la clase: %+v %q", saved, q, q.String())
		}
	}
	if q := issues.ParseQuery(`tipo:"Deuda técnica"`); q.TypeName != "Deuda técnica" || q.Kind != "" {
		t.Errorf("nombre de tipo: %+v", q)
	}
	for _, s := range []string{"tipo:ninguno", "no:tipo"} {
		if q := issues.ParseQuery(s); q.TypeName != issues.NoType {
			t.Errorf("%s: %+v", s, q)
		}
	}
}
