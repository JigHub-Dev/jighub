package notify_test

import (
	"testing"

	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestSilenciarAUnaPersonaCallaASusAgentes(t *testing.T) {
	ctx, q, org, p, users := setup(t)
	carmen, ana, bea := users[0], users[1], users[2]
	// Cuenta de agente: la cubre la consulta.
	if _, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "claude-ana", DisplayName: "Claude de Ana", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	// Nombre de jig vinculado a ana: lo cubre el vínculo de la organización.
	if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"robot"}, UserID: ana.ID, CreatedBy: ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.MuteAgent(ctx, store.MuteAgentParams{UserID: carmen.ID, Agent: "ana"}); err != nil {
		t.Fatal(err)
	}
	if yes, err := q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: carmen.ID, Agent: "claude-ana"}); err != nil || !yes {
		t.Fatalf("el agente de una persona silenciada: %v %v", yes, err)
	}
	if yes, _ := q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: bea.ID, Agent: "claude-ana"}); yes {
		t.Fatal("el silencio es de quien lo puso")
	}
	hub := notify.New(q, nil, nil)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindIncident, Actor: "robot", Subject: "incidente:1", Title: "main en rojo", Key: "silencio:1"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := q.CountOpenNotifications(ctx, carmen.ID); c != 0 {
		t.Fatalf("carmen silenció a quien responde por robot: %d", c)
	}
	if c, _ := q.CountOpenNotifications(ctx, bea.ID); c != 1 {
		t.Fatalf("a bea sí le llega: %d", c)
	}
}
