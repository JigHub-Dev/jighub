package community_test

import (
	"testing"
	"time"

	"jighub/internal/store"
)

// El directorio solo trae agentes publicados con trabajo en verde, primero el que aceptó gente ajena aunque haya entrado menos.
func TestAgentesPublicosPorGenteAjena(t *testing.T) {
	e := newEnv(t)
	otro, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot-beto", DisplayName: "robot-beto", ResponsibleUserID: &e.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	oculto, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot-oculto", DisplayName: "robot-oculto", ResponsibleUserID: &e.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	publicar := func(id any) {
		if _, err := e.pool.Exec(e.ctx, `UPDATE users SET agent_public = true WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	publicar(e.bot.ID)
	publicar(otro.ID)
	p := e.publico(t, "agentes")
	for i := int64(1); i <= 20; i++ {
		e.land(t, p, i, "robot-ana", "ana", "t", time.Hour)
	}
	e.land(t, p, 21, "robot-beto", "beto", "t", time.Hour)
	e.land(t, p, 22, "robot-oculto", "beto", "t", time.Hour)
	e.run(t, p, time.Minute, true, 22)
	// Una persona ajena revisa lo del agente de beto; el responsable del otro se revisa a sí mismo y no cuenta.
	for tx, who := range map[int64]store.User{21: e.ana, 1: e.ana} {
		if _, err := e.pool.Exec(e.ctx, `INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_id, reviewer_name) VALUES ($1, $2, 'ok', 'user', $3, $4)`,
			p.ID, tx, who.ID, who.Handle); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.PublicAgents(e.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Handle != "robot-beto" || got[0].AcceptedBy != 1 || got[1].AcceptedBy != 0 {
		t.Fatalf("directorio: %+v (oculto %s no debe salir)", got, oculto.Handle)
	}
	if got[0].Responsible != "beto" || len(got[0].In) != 1 {
		t.Fatalf("datos: %+v", got[0])
	}
	if found, err := e.svc.PublicAgents(e.ctx, "nadie-asi"); err != nil || len(found) != 0 {
		t.Fatalf("filtro: %v %+v", err, found)
	}
}
