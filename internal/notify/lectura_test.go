package notify_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func inbox(t *testing.T, ctx context.Context, q store.Querier, u store.User) []store.ListInboxRow {
	t.Helper()
	rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func shown(t *testing.T, ctx context.Context, q store.Querier, u store.User) []string {
	t.Helper()
	readers := notify.NewReader(q)
	var out []string
	for _, n := range inbox(t, ctx, q, u) {
		if readers.Shows(ctx, authz.ActorOf(u), n.Kind, n.ProjectID, n.Detail) {
			out = append(out, n.Kind)
		}
	}
	return out
}

// Quien propuso y después perdió el acceso no recibe más extractos ni sigue viendo los de antes; lo que habla de su cuenta
// (una sanción) sí le llega.
func TestSinLecturaNoHayAvisoDelProyecto(t *testing.T) {
	ctx, q, org, p, users := setup(t)
	ana := users[1]
	hub := notify.New(q, nil, nil)
	comment := func(key string) notify.Event {
		return notify.Event{Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{ana.ID}, Actor: "bea", Subject: "propuesta #1",
			Title: "@bea comentó en tu propuesta #1", Body: "la clave del banco está en config", Key: key, Mail: notify.CatReply}
	}
	if _, err := hub.Publish(ctx, comment("c:1")); err != nil {
		t.Fatal(err)
	}
	if got := shown(t, ctx, q, ana); len(got) != 1 {
		t.Fatalf("con acceso, le llega y lo ve: %v", got)
	}

	if _, err := q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: org.ID, UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	if got := shown(t, ctx, q, ana); len(got) != 0 {
		t.Fatalf("lo guardado ya no se enseña a quien no lee: %v", got)
	}
	// Ni por Targets explícitos, venga del tipo que venga.
	for i, k := range []notify.Kind{notify.KindProposal, notify.KindMention, notify.KindDecision} {
		ev := comment("c:fuera:" + string(rune('a'+i)))
		ev.Kind, ev.Subject = k, "otro"
		if _, err := hub.Publish(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if rows := inbox(t, ctx, q, ana); len(rows) != 1 {
		t.Fatalf("no se le guarda nada nuevo del proyecto: %+v", rows)
	}
	var to []string
	m := mailbox(q, &to)
	flush(t, ctx, m, &to) // el aviso que quedó encolado tampoco sale

	sancion := comment("sancion:1")
	sancion.Kind, sancion.Subject, sancion.Title, sancion.Body, sancion.Mail = notify.KindSanction, "sanción 1", "Tienes una sanción", "", ""
	if _, err := hub.Publish(ctx, sancion); err != nil {
		t.Fatal(err)
	}
	if got := shown(t, ctx, q, ana); len(got) != 1 || got[0] != string(notify.KindSanction) {
		t.Fatalf("la sanción llega aunque no lea el proyecto: %v", got)
	}
}

// Ataque: un resumen de seguidos guardado antes de anotar sus proyectos puede nombrar uno que ya es privado. Sin proyectos
// anotados no se enseña (web y API pasan por Shows) ni sale por correo, ni siquiera a quien sigue siendo miembro.
func TestResumenSinProyectosNoSeEnsenaNiSeEnvia(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Digest: "dia"}); err != nil {
		t.Fatal(err)
	}
	resumen := func(detail string) {
		if _, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: ana.ID, Kind: string(notify.KindFollowDigest), Urgency: string(notify.Summary),
			Title: "Esta semana, de lo que sigues: 3 lands en 1 tarea", Body: "• «rotar la clave del banco» en equipo/secreto: 3 lands",
			Href: "/actividad?fuente=seguidos", Detail: []byte(detail)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, detail := range []string{`{}`, `{"lands":3,"tareas":1,"semana":"2026-W51"}`, `{"proyectos":null}`, `{"proyectos":[]}`, `{"proyectos":"equipo/secreto"}`} {
		resumen(detail)
	}
	if got := shown(t, ctx, q, ana); len(got) != 0 {
		t.Fatalf("un resumen sin proyectos anotados no se enseña: %v", got)
	}
	var out []correo
	m := buzon(q, &out)
	enviar(t, ctx, m, 0)
	if len(out) != 0 {
		t.Fatalf("salió un resumen sin proyectos anotados: %+v", out)
	}
	if rows, err := q.ListPendingEmail(ctx, store.ListPendingEmailParams{Ahora: pgtype.Timestamptz{Time: time.Now(), Valid: true}, MaxFilas: 10}); err != nil || len(rows) != 0 {
		t.Fatalf("se da por cerrado, no queda en cola: %+v (%v)", rows, err)
	}
	// Con sus proyectos anotados y legibles, sí.
	resumen(`{"proyectos":["` + p.ID.String() + `"]}`)
	if got := shown(t, ctx, q, ana); len(got) != 1 {
		t.Fatalf("el resumen comprobable se enseña: %v", got)
	}
	enviar(t, ctx, m, 1)
}

// Un resumen de tarea que ya estaba abierto al actualizar cuenta en el correo solo lo nuevo; en la web sigue entero.
func TestElCorreoNoCuentaLoAnteriorDeUnResumen(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	conCorreo(t, ctx, q, ana)
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Digest: "hora"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: ana.ID, ProjectID: &p.ID, Kind: string(notify.KindDigest), Urgency: string(notify.Summary),
		Title: "14 lands de la tarea «login», 2 revertidos", Detail: []byte(`{"tarea":"login","lands":14,"revertidos":2,"antes":12,"antes_revertidos":2}`)}); err != nil {
		t.Fatal(err)
	}
	var out []correo
	m := buzon(q, &out)
	m.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	enviar(t, ctx, m, 1)
	if !strings.Contains(out[0].body, "2 lands de la tarea «login»") || strings.Contains(out[0].body+out[0].subject, "14 lands") || strings.Contains(out[0].body, "revertido") {
		t.Fatalf("el correo cuenta lo anterior: %q\n%s", out[0].subject, out[0].body)
	}
}
