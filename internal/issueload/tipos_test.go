package issueload_test

// El tipo de un issue viaja por nombre: se enlaza con el que ya haya aquí y, si no lo hay, el issue entra sin tipo y el resumen
// lo dice. No se crean tipos.

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issuefile"
	"jighub/internal/issues"
)

func TestElTipoEntraPorNombreOSinEl(t *testing.T) {
	e := setup(t)
	f := hostile()
	// El 3 trae uno de fábrica escrito de otra forma; el 5, uno que aquí no hay y que además intenta colar texto.
	f.issues[0].Type = "  ERROR "
	f.issues[1].Type = "Soporte\u202e\u200b\n" + strings.Repeat("x", 500)
	for n := 10; n < 30; n++ {
		x := f.issues[0]
		x.Number, x.Type, x.Assignees = n, fmt.Sprintf("Raro %d", n), nil
		f.issues = append(f.issues, x)
	}
	id := e.checked(t, f)
	row := e.row(t, id)
	if row.State != "checked" || row.Untyped != 21 || len(row.UnknownTypes) != 10 {
		t.Fatalf("comprobado: %+v", row)
	}
	for _, name := range row.UnknownTypes {
		if len([]rune(name)) > issues.MaxTypeName || strings.ContainsAny(name, "\u202e\u200b\n") {
			t.Errorf("nombre sin limpiar: %q", name)
		}
	}
	if !slices.ContainsFunc(row.UnknownTypes, func(s string) bool { return strings.HasPrefix(s, "Soporte x") }) {
		t.Errorf("falta el nombre que no está: %q", row.UnknownTypes)
	}
	if row := e.apply(t, id); row.State != "done" || row.Untyped != 21 {
		t.Fatalf("la fila: %+v", row)
	}
	if n := e.count(t, "SELECT count(*) FROM issue_types"); n != 3 {
		t.Errorf("tipos: %d, no se crean al importar", n)
	}
	if n := e.count(t, "SELECT count(*) FROM issues i JOIN issue_types t ON t.id = i.type_id WHERE i.number = 3 AND t.name = 'Error'"); n != 1 {
		t.Error("el #3 no quedó como Error")
	}
	if n := e.count(t, "SELECT count(*) FROM issues WHERE type_id IS NOT NULL"); n != 1 {
		t.Errorf("con tipo: %d", n)
	}
}

// Un archivo de antes no trae el campo: entra igual y no dice nada de tipos.
func TestUnArchivoSinTiposSigueEntrando(t *testing.T) {
	e := setup(t)
	row := e.apply(t, e.checked(t, hostile()))
	if row.State != "done" || row.Untyped != 0 || len(row.UnknownTypes) != 0 {
		t.Fatalf("la fila: %+v", row)
	}
}

func TestExportarLlevaElTipo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	e.source(t, iss)
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}
	if _, err := iss.CreateType(ctx, cp.OrgID, "Deuda técnica", "6b7280"); err != nil {
		t.Fatal(err)
	}
	if err := iss.SetType(ctx, cp, 1, conv.User(e.ana.ID, "ana"), "Deuda técnica"); err != nil {
		t.Fatal(err)
	}
	first := export(t, ex, e.proj, e.ana)
	was := lines[issuefile.Issue](t, first, issuefile.IssuesName)
	if len(was) != 2 || was[0].Type != "Deuda técnica" || was[1].Type != "" {
		t.Fatalf("exportado: %+v", was)
	}

	to := e.another(t, "con-tipos")
	row, err := e.svc.Receive(ctx, to, e.ana, bytes.NewReader(first), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Confirm(ctx, to, e.ana, row.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.row(t, row.ID); got.State != "done" || got.Untyped != 0 {
		t.Fatalf("la fila: %+v", got)
	}
	is := lines[issuefile.Issue](t, export(t, ex, to, e.ana), issuefile.IssuesName)
	if len(is) != 2 || is[0].Type != "Deuda técnica" || is[1].Type != "" {
		t.Fatalf("en el destino: %+v", is)
	}
}
