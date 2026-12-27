package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
)

// Una roja que @verde ya dejó atrás no cuenta como rojo en ninguna de las lecturas: portada, filtro «en verde» y lista de rojos.
func TestRojaYaSuperada(t *testing.T) {
	e := newEnv(t)
	e.external(t, e.proj, 5, "robot-ana", "ana", "uno", time.Hour)
	e.run(t, e.proj, time.Minute, false, 5)
	check := func(red bool) {
		t.Helper()
		cards, err := e.svc.CardsOf(e.ctx, []uuid.UUID{e.proj.ID})
		if err != nil || len(cards) != 1 || cards[0].LastRunOK == nil {
			t.Fatalf("portada: %v %+v", err, cards)
		}
		if *cards[0].LastRunOK == red {
			t.Errorf("portada: en rojo %v, quería %v", !*cards[0].LastRunOK, red)
		}
		runs, err := e.svc.RedRuns(e.ctx, []uuid.UUID{e.proj.ID})
		if err != nil || (len(runs) == 1) != red {
			t.Errorf("lista de rojos: %v %+v, quería rojo %v", err, runs, red)
		}
		green, err := e.svc.FilterIDs(e.ctx, []uuid.UUID{e.proj.ID}, community.ExploreQuery{GreenOnly: true})
		if err != nil || (len(green) == 0) != red {
			t.Errorf("filtro en verde: %v %v, quería rojo %v", err, green, red)
		}
	}
	check(true)
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO project_now (project_id, red, green, tip, busy, idle, approvals, held, read_at)
		VALUES ($1, false, 5, 5, 0, 0, 0, 0, now())`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	check(false)
}
