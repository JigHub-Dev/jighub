package issueload_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issuefile"
)

// La fecha límite y sus cambios salen, entran y vuelven a salir iguales; la que ya está encima entra sin aviso.
func TestLaFechaLimiteViaja(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ex, iss := e.exporter()
	e.source(t, iss)
	cp := conv.Project{ID: e.proj.ID, OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: e.proj.Slug}
	past := time.Now().UTC().AddDate(0, 0, -2).Format(time.DateOnly)
	for n, due := range map[int]string{1: past, 2: "2099-01-31"} {
		if err := iss.SetDue(ctx, cp, n, conv.User(e.ana.ID, "ana"), due); err != nil {
			t.Fatal(err)
		}
	}
	first := export(t, ex, e.proj, e.ana)

	to := e.another(t, "destino")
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
	if got := e.row(t, row.ID); got.State != "done" {
		t.Fatalf("la fila: %+v", got)
	}

	got := lines[issuefile.Issue](t, export(t, ex, to, e.ana), issuefile.IssuesName)
	if len(got) != 2 || got[0].DueOn != past || got[1].DueOn != "2099-01-31" {
		t.Fatalf("fechas en el destino: %+v", got)
	}
	changes := 0
	for _, ev := range lines[issuefile.Event](t, export(t, ex, to, e.ana), issuefile.EventsName) {
		if ev.Kind == "due" {
			changes++
			if ev.Data["to"] != got[ev.Issue-1].DueOn || ev.Data["from"] != "" {
				t.Errorf("cambio de fecha: %+v", ev)
			}
		}
	}
	if changes != 2 {
		t.Errorf("cambios de fecha en la línea de tiempo: %d", changes)
	}
	// La de hace dos días no se avisa en el destino; la lejana queda para su víspera.
	if n := e.count(t, "SELECT count(*) FROM issues WHERE due_quiet = due_on"); n != 1 {
		t.Errorf("fechas calladas: %d", n)
	}
}
