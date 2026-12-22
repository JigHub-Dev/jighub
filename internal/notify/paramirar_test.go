package notify_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestPlanStalledGoesToWhoAnswersForTheAgent(t *testing.T) {
	u := ids(3) // 0 dueño, 1 responsable del agente, 2 miembro
	who := notify.Who{Members: u, Approvers: u[:1], Responsible: u[1:2], Level: map[uuid.UUID]notify.Level{}, Muted: map[uuid.UUID]bool{}}
	ev := notify.Event{Project: store.Project{ID: uuid.New()}, Kind: notify.KindStalled, Actor: "ana", Subject: "parado:jig-01"}
	if d := notify.Plan(ev, who); len(d) != 1 || d[0].User != u[1] || d[0].Urgency != notify.Immediate || d[0].Group != "" {
		t.Fatalf("el agente parado avisa de inmediato solo a quien responde por él: %+v", d)
	}
	who.Responsible = nil
	if d := notify.Plan(ev, who); len(d) != 1 || d[0].User != u[0] {
		t.Fatalf("sin responsable conocido, avisa a quien administra: %+v", d)
	}
}

func inboxIDs(t *testing.T, q store.Querier, u store.User) []int64 {
	t.Helper()
	rows, err := q.ListInbox(context.Background(), store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	var out []int64
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func newNotice(t *testing.T, q store.Querier, p store.Project, u store.User, key string) store.Notification {
	t.Helper()
	n, err := q.InsertNotification(context.Background(), store.InsertNotificationParams{UserID: u.ID, ProjectID: &p.ID, Kind: "incidente", Urgency: "inmediata", Subject: key, Title: key, Detail: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSnoozedLeavesTheCounterUntilItReturns(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	u := users[1]
	n := newNotice(t, q, p, u, "incidente 1")
	count := func() int64 { c, _ := q.CountOpenNotifications(ctx, u.ID); return c }
	if count() != 1 {
		t.Fatal("un aviso nuevo cuenta")
	}
	until := time.Now().Add(time.Hour)
	if err := q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: n.ID, UserID: u.ID, Until: pgtype.Timestamptz{Time: until, Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if count() != 0 {
		t.Fatal("un aviso pospuesto no cuenta hasta que vuelve")
	}
	rows, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if len(rows) != 1 || !rows[0].SnoozedUntil.Valid || !rows[0].SnoozedUntil.Time.After(time.Now()) {
		t.Fatalf("lo pospuesto sigue en la consulta con su hora: %+v", rows)
	}
	// Pasada la hora vuelve solo, como nuevo.
	past := pgtype.Timestamptz{Time: time.Now().Add(-time.Minute), Valid: true}
	if err := q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: n.ID, UserID: u.ID, Until: past}); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatal("cumplida la hora, el aviso vuelve a contar")
	}
	// Despertarlo a mano también lo devuelve.
	_ = q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: n.ID, UserID: u.ID, Until: pgtype.Timestamptz{Time: until, Valid: true}})
	if err := q.WakeNotification(ctx, store.WakeNotificationParams{ID: n.ID, UserID: u.ID}); err != nil {
		t.Fatal(err)
	}
	if count() != 1 {
		t.Fatal("despertar lo devuelve")
	}
	// Otra persona no puede posponer lo ajeno.
	_ = q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: n.ID, UserID: users[2].ID, Until: pgtype.Timestamptz{Time: until, Valid: true}})
	if count() != 1 {
		t.Fatal("lo ajeno no se pospone")
	}
}

func TestMarkDoneInBulkKeepsSavedAndSnoozedAndUnreadReopens(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	u := users[1]
	plain := newNotice(t, q, p, u, "incidente 1")
	saved := newNotice(t, q, p, u, "incidente 2")
	snoozed := newNotice(t, q, p, u, "incidente 3")
	if err := q.SaveNotification(ctx, store.SaveNotificationParams{ID: saved.ID, UserID: u.ID, Saved: true}); err != nil {
		t.Fatal(err)
	}
	_ = q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: snoozed.ID, UserID: u.ID, Until: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	if err := q.MarkNotificationsDone(ctx, store.MarkNotificationsDoneParams{UserID: u.ID, Ids: []int64{plain.ID, saved.ID, snoozed.ID}}); err != nil {
		t.Fatal(err)
	}
	open, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	got := map[int64]bool{}
	for _, r := range open {
		got[r.ID] = true
	}
	if got[plain.ID] || !got[saved.ID] || !got[snoozed.ID] {
		t.Fatalf("«Marcar como hecho» cierra lo suelto y deja lo guardado y lo pospuesto: %v", got)
	}
	// Cerrar a propósito un guardado sí lo cierra y lo suelta.
	_ = q.MarkNotificationDone(ctx, store.MarkNotificationDoneParams{ID: saved.ID, UserID: u.ID})
	if len(inboxIDs(t, q, u)) != 1 {
		t.Fatal("el guardado se cierra cuando la persona lo cierra")
	}
	// No leído: vuelve a «nueva», también desde «hecha».
	_ = q.MarkNotificationSeen(ctx, store.MarkNotificationSeenParams{ID: snoozed.ID, UserID: u.ID})
	_ = q.WakeNotification(ctx, store.WakeNotificationParams{ID: snoozed.ID, UserID: u.ID})
	if c, _ := q.CountOpenNotifications(ctx, u.ID); c != 0 {
		t.Fatalf("visto no cuenta: %d", c)
	}
	_ = q.MarkNotificationUnread(ctx, store.MarkNotificationUnreadParams{ID: snoozed.ID, UserID: u.ID})
	_ = q.MarkNotificationUnread(ctx, store.MarkNotificationUnreadParams{ID: plain.ID, UserID: u.ID})
	if c, _ := q.CountOpenNotifications(ctx, u.ID); c != 2 {
		t.Fatalf("«no leído» devuelve el aviso al contador, también si estaba hecho: %d", c)
	}
}

func TestStalledNotifiesOnceMutedAgentsAreSkippedAndItCloses(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	hub := notify.New(q, nil, nil)
	// carmen (dueño) es quien administra: sin responsable conocido para «robot», el aviso va a él.
	ev := notify.Event{Project: p, Kind: notify.KindStalled, Actor: "robot", Subject: "parado:jig-01", Title: "robot lleva más de 2 h sin actividad en jig-01", Key: "parado:p:jig-01:1"}
	for i := 0; i < 2; i++ {
		if _, err := hub.Publish(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if c, _ := q.CountOpenNotifications(ctx, users[0].ID); c != 1 {
		t.Fatalf("el aviso de parada llega una vez: %d", c)
	}
	hub.Resolve(ctx, p, notify.KindStalled, "parado:jig-01")
	if c, _ := q.CountOpenNotifications(ctx, users[0].ID); c != 0 {
		t.Fatal("al volver la actividad el aviso se cierra")
	}
	// Quien silenció al agente no recibe la parada.
	_ = q.MuteAgent(ctx, store.MuteAgentParams{UserID: users[0].ID, Agent: "robot"})
	ev.Key, ev.Subject = "parado:p:jig-02:1", "parado:jig-02"
	_, _ = hub.Publish(ctx, ev)
	if c, _ := q.CountOpenNotifications(ctx, users[0].ID); c != 0 {
		t.Fatal("un agente silenciado no avisa de su parada")
	}
	// ResolveExcept cierra lo que ya no está entre las paradas actuales.
	_ = q.UnmuteAgent(ctx, store.UnmuteAgentParams{UserID: users[0].ID, Agent: "robot"})
	for _, k := range []string{"a", "b"} {
		e := ev
		e.Key, e.Subject = "parado:p:"+k+":1", "parado:"+k
		_, _ = hub.Publish(ctx, e)
	}
	hub.ResolveExcept(ctx, p, notify.KindStalled, []string{"parado:b"})
	rows, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: users[0].ID, MaxFilas: 50})
	if len(rows) != 1 || rows[0].Subject != "parado:b" {
		t.Fatalf("solo queda abierta la parada que sigue: %+v", rows)
	}
}

func TestMailSkipsKindsTheUserTurnedOff(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	hub := notify.New(q, nil, nil)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: users[0].ID, Email: "carmen@ejemplo.test", EmailImmediate: true, Digest: "nunca", EmailOffKinds: []string{"aprobacion"}}); err != nil {
		t.Fatal(err)
	}
	_, _ = hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindApproval, Subject: "A3", Title: "A3 espera aprobación", Key: "ap:3"})
	_, _ = hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindStalled, Actor: "robot", Subject: "parado:f", Title: "robot lleva más de 2 h sin actividad en f", Key: "parado:p:f:1"})
	var sent []string
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: []byte("clave de prueba")}, Transport: func(to, subj, body, _, _ string) error {
		sent = append(sent, subj+"|"+body)
		return nil
	}}
	if n, err := m.Flush(ctx); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if strings.Contains(sent[0], "A3 espera") || !strings.Contains(sent[0], "sin actividad") {
		t.Fatalf("el correo omite el tipo apagado y lleva el resto:\n%s", sent[0])
	}
	// Los avisos siguen en la web.
	if c, _ := q.CountOpenNotifications(ctx, users[0].ID); c != 2 {
		t.Fatalf("apagar el correo de un tipo no quita el aviso de la web: %d", c)
	}
}
