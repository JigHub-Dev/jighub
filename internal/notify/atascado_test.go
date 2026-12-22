package notify_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// «atascado» va a quienes administran y a quien responde por los agentes afectados, cada uno una vez, de forma inmediata; nunca al
// resto de los miembros ni a quien está en «todo».
func TestPlanStuckGoesToApproversAndResponsibleOnce(t *testing.T) {
	u := ids(5) // 0 y 1 administran, 1 y 2 responden por agentes del lote, 3 es un miembro más, 4 está en «todo»
	who := notify.Who{
		Members: u, Approvers: u[:2], Responsible: u[1:3],
		Level: map[uuid.UUID]notify.Level{u[3]: notify.LevelExceptions, u[4]: notify.LevelAll},
	}
	d := notify.Plan(notify.Event{Project: store.Project{ID: uuid.New()}, Kind: notify.KindStuck, Subject: "lote 9"}, who)
	got := map[uuid.UUID]int{}
	for _, x := range d {
		got[x.User]++
		if x.Urgency != notify.Immediate || x.Group != "" {
			t.Errorf("un lote atascado avisa en el momento y sin agrupar: %+v", x)
		}
	}
	for i, want := range []int{1, 1, 1, 0, 0} {
		if got[u[i]] != want {
			t.Errorf("persona %d: %d avisos, quería %d", i, got[u[i]], want)
		}
	}
	// Sin nadie que responda, igualmente llega a quienes administran.
	who.Responsible = nil
	if d := notify.Plan(notify.Event{Kind: notify.KindStuck}, who); len(d) != 2 {
		t.Errorf("sin responsables llega a quienes administran: %+v", d)
	}
}

func TestStuckIsAMailKindAndStuckAfterIsTenMinutes(t *testing.T) {
	found := false
	for _, k := range notify.MailKinds {
		found = found || k == notify.KindStuck
	}
	if !found {
		t.Error("el correo del aviso «atascado» debe poder apagarse en Ajustes")
	}
	if notify.StuckAfter.Minutes() != 10 {
		t.Errorf("la cola se considera atascada tras 10 min: %v", notify.StuckAfter)
	}
}

// El responsable de cada agente del lote (`Data["agents"]`) recibe el aviso, aunque no administre; un agente sin cuenta no rompe nada.
func TestStuckReachesTheResponsibleOfEveryAgentInTheBatch(t *testing.T) {
	ctx, q, _, p, users := setup(t) // carmen (dueño), ana y bea (colaboradoras)
	hub := notify.New(q, nil, nil)
	ev := notify.Event{Project: p, Kind: notify.KindStuck, Subject: "lote 9", Title: "La cola lleva 11 min con un lote compilando", Href: "/equipo/jig/cola#lote-9",
		Data: map[string]any{"agents": []string{"bea", "robot-sin-cuenta"}}, Key: "atascado:p:lote:9"}
	if ok, err := hub.Publish(ctx, ev); err != nil || !ok {
		t.Fatalf("publicar: ok=%v err=%v", ok, err)
	}
	if ok, _ := hub.Publish(ctx, ev); ok {
		t.Fatal("publicar dos veces el mismo lote no avisa dos veces")
	}
	for i, want := range []int64{1, 0, 1} { // carmen administra; ana no tiene que ver; bea responde por «bea»
		if n, _ := q.CountOpenNotifications(ctx, users[i].ID); n != want {
			t.Errorf("%s: %d avisos abiertos, quería %d", users[i].Handle, n, want)
		}
	}
	// Al terminar el lote se cierra.
	hub.Resolve(ctx, p, notify.KindStuck, "lote 9")
	for _, u := range []store.User{users[0], users[2]} {
		if n, _ := q.CountOpenNotifications(ctx, u.ID); n != 0 {
			t.Errorf("%s: el aviso del lote debe cerrarse al terminar", u.Handle)
		}
	}
}
