package notify_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

func TestPlanDecisionGoesToWhoAnswersAndTheRequesterNotToApprovers(t *testing.T) {
	u := ids(4) // 0 dueño que aprueba, 1 responsable del agente, 2 quien la pidió, 3 miembro
	who := notify.Who{Members: u, Approvers: u[:1], Responsible: u[1:3], Level: map[uuid.UUID]notify.Level{}, Muted: map[uuid.UUID]bool{}}
	ev := notify.Event{Project: store.Project{ID: uuid.New()}, Kind: notify.KindDecision, Actor: "robot", Subject: "A3"}
	d := notify.Plan(ev, who)
	if len(d) != 2 || d[0].User != u[1] || d[1].User != u[2] {
		t.Fatalf("la decisión va a quien responde por el agente y a quien la pidió, no a quienes aprueban: %+v", d)
	}
	for _, x := range d {
		if x.Urgency != notify.Immediate || x.Group != "" {
			t.Fatalf("la decisión es inmediata y no se agrupa: %+v", x)
		}
	}
	// Una persona que es a la vez destino explícito y responsable recibe un solo aviso.
	ev.Targets = []uuid.UUID{u[1]}
	if d := notify.Plan(ev, who); len(d) != 2 {
		t.Fatalf("sin duplicados: %+v", d)
	}
	// Sin responsable conocido no se inventa un destinatario (a diferencia de una reversión, no pide a quien administra).
	who.Responsible = nil
	ev.Targets = nil
	if d := notify.Plan(ev, who); len(d) != 0 {
		t.Fatalf("sin responsable ni solicitante no avisa a nadie: %+v", d)
	}
}

func TestDecisionNoticeClosesThePendingOneAndSkipsTheDecider(t *testing.T) {
	ctx, q, _, p, users := setup(t) // carmen (dueño), ana, bea
	hub := notify.New(q, nil, nil)
	carmen, ana, bea := users[0], users[1], users[2]
	// A3 espera: el aviso de pendiente llega a quien aprueba (carmen).
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindApproval, Actor: "bea", Subject: "A3", Title: "A3 espera aprobación en jig", Key: "aprobacion:p:A3:5"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := q.CountOpenNotifications(ctx, carmen.ID); c != 1 {
		t.Fatalf("el aviso de pendiente llega a quien aprueba: %d", c)
	}
	// carmen aprueba. Responde por «bea» el usuario bea (mismo nombre) y el land lo declaró «ana».
	ev := notify.Event{
		Project: p, Kind: notify.KindDecision, Actor: "bea", Subject: "A3", Tx: 41, Resolves: notify.KindApproval,
		Title: "A3 aprobada por carmen: ya entró como @41", Href: "/equipo/jig/aprobaciones/historial#A3",
		Data: map[string]any{"human": "ana"}, Key: "decision:p:A3:5", Except: []uuid.UUID{carmen.ID},
	}
	for i := 0; i < 2; i++ { // repetir no duplica
		if ok, err := hub.Publish(ctx, ev); err != nil || ok != (i == 0) {
			t.Fatalf("publicación %d: ok=%v err=%v", i, ok, err)
		}
	}
	if c, _ := q.CountOpenNotifications(ctx, carmen.ID); c != 0 {
		t.Fatalf("quien decidió no recibe el aviso y el de pendiente se cierra: %d", c)
	}
	for _, u := range []store.User{ana, bea} {
		rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Kind != "decision" || rows[0].Subject != "A3" || rows[0].Href != "/equipo/jig/aprobaciones/historial#A3" || rows[0].Urgency != "inmediata" {
			t.Fatalf("%s: esperaba un aviso «decision» inmediato con enlace al historial: %+v", u.Handle, rows)
		}
	}
	// Si ana es quien decide, no se avisa a sí misma y el aviso llega solo a bea.
	ev.Subject, ev.Key, ev.Except = "A4", "decision:p:A4:6", []uuid.UUID{ana.ID}
	if _, err := hub.Publish(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if rows, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: ana.ID, MaxFilas: 50}); len(rows) != 1 {
		t.Fatalf("ana decidió A4: no recibe su aviso: %+v", rows)
	}
	if rows, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: bea.ID, MaxFilas: 50}); len(rows) != 2 {
		t.Fatalf("bea recibe las dos decisiones: %+v", rows)
	}
}

func TestDecisionIsAMailKindAndSentByMail(t *testing.T) {
	if !slices.Contains(notify.PersonalCategories, notify.CatReview) {
		t.Fatal("la decisión sobre lo tuyo tiene su interruptor de correo en Ajustes de avisos")
	}
	ctx, q, _, p, users := setup(t)
	hub := notify.New(q, nil, nil)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: users[2].ID, Email: "bea@ejemplo.test", EmailImmediate: true, Digest: "nunca"}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindDecision, Actor: "bea", Subject: "A3", Title: "A3 rechazada por carmen: toca pagos sin prueba", Key: "decision:p:A3:5"}); err != nil {
		t.Fatal(err)
	}
	var sent []string
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: []byte("clave de prueba")}, Transport: func(to, subj, body, _, _ string) error {
		sent = append(sent, to+"|"+subj+"|"+body)
		return nil
	}}
	if n, err := m.Flush(ctx); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "bea@ejemplo.test") || !strings.Contains(sent[0], "A3 rechazada por carmen") {
		t.Fatalf("el correo inmediato lleva la decisión: %v", sent)
	}
}
