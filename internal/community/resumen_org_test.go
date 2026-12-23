package community_test

import (
	"testing"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

// El resumen de una organización suma solo los proyectos que le pasan y deja fuera los quietos.
func TestResumenDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	uno := e.publico(t, "resumen-uno")
	dos := e.publico(t, "resumen-dos")
	quieto := e.publico(t, "resumen-quieto")
	fuera := e.publico(t, "resumen-fuera")
	e.land(t, uno, 1, "ana", "ana", "t", time.Hour)
	e.land(t, uno, 2, "beto", "beto", "t", time.Hour)
	e.revert(t, uno, 3, 2)
	e.run(t, uno, time.Minute, true, 3)
	e.land(t, dos, 1, "ana", "ana", "t", time.Hour)
	e.land(t, fuera, 1, "ana", "ana", "t", time.Hour)
	from, to, err := community.PeriodWindow("7", "", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.OrgPeriodSummary(e.ctx, "acme", []store.Project{uno, dos, quieto}, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got.Visible != 3 || got.Active != 2 || got.Totals.Landed != 3 || got.Totals.Verified != 1 || got.Totals.Pending != 1 || got.Totals.Reverted != 1 {
		t.Fatalf("totales: %+v", got)
	}
	if len(got.Projects) != 2 || got.Projects[0].Project != "acme/resumen-uno" || got.Projects[1].Project != "acme/resumen-dos" {
		t.Fatalf("orden: %+v", got.Projects)
	}
	got, err = e.svc.OrgPeriodSummary(e.ctx, "acme", nil, from, to)
	if err != nil || got.Visible != 0 || len(got.Projects) != 0 || got.Totals.Landed != 0 {
		t.Fatalf("sin proyectos: %+v %v", got, err)
	}
}
