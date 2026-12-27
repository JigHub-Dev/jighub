package notify_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/google/uuid"

	"context"
	"jighub/internal/dbtest"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// La política de COMUNIDAD §8: el resumen de seguidos va solo a quien lo recibe, como resumen y sin agrupar con los de tareas.
func TestPlanFollowDigestGoesOnlyToItsTarget(t *testing.T) {
	u := ids(3)
	who := notify.Who{Members: u, Approvers: u, Level: map[uuid.UUID]notify.Level{u[0]: notify.LevelAll, u[1]: notify.LevelAll}, Muted: map[uuid.UUID]bool{}}
	d := notify.Plan(notify.Event{Kind: notify.KindFollowDigest, Targets: []uuid.UUID{u[2]}}, who)
	if len(d) != 1 || d[0].User != u[2] || d[0].Urgency != notify.Summary || d[0].Group != "" {
		t.Fatalf("el resumen de seguidos va solo a su destinatario, sin grupo: %+v", d)
	}
	if d := notify.Plan(notify.Event{Kind: notify.KindFollowDigest}, who); len(d) != 0 {
		t.Fatalf("sin destinatario no avisa a nadie (así se anota una semana sin novedades): %+v", d)
	}
}

// Una estrella o un seguidor nuevo nunca avisan: no existe un tipo de evento para ellos.
func TestNoKindForStarsOrNewFollowers(t *testing.T) {
	who := notify.Who{Level: map[uuid.UUID]notify.Level{}, Muted: map[uuid.UUID]bool{}}
	u := ids(2)
	who.Members, who.Approvers, who.Responsible = u, u, u
	for _, k := range []notify.Kind{"estrella", "seguidor", "star", "follow", "seguidor-nuevo"} {
		if d := notify.Plan(notify.Event{Kind: k, Targets: u}, who); len(d) != 0 {
			t.Errorf("%q no debe avisar: %+v", k, d)
		}
	}
}

func TestFollowDigestText(t *testing.T) {
	lines := []notify.FollowLine{
		{Project: "Acme / herramientas", Task: "migrar", Lands: 12, Reverted: 1, Agents: []string{"robot-ana"}},
		{Project: "Acme / herramientas", Lands: 1},
	}
	title, body := notify.FollowDigestText(idioma.Con(context.Background(), "es"), 13, 2, lines)
	if title != "Esta semana, de lo que sigues: 13 lands en 2 tareas" {
		t.Errorf("título: %q", title)
	}
	for _, want := range []string{"• «migrar» en Acme / herramientas: 12 lands, 1 revertido (robot-ana)", "• sin tarea en Acme / herramientas: 1 land"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q en %q", want, body)
		}
	}
	// Con más tareas de las que caben, el cuerpo dice cuántas quedan fuera.
	var many []notify.FollowLine
	for i := 0; i < notify.FollowDigestMaxLines+3; i++ {
		many = append(many, notify.FollowLine{Project: "A / b", Task: "t", Lands: 1})
	}
	_, body = notify.FollowDigestText(idioma.Con(context.Background(), "es"), len(many), len(many), many)
	if !strings.Contains(body, "y 3 tareas más.") || strings.Count(body, "•") != notify.FollowDigestMaxLines {
		t.Errorf("recorte: %q", body)
	}
	if k := notify.FollowDigestKey(uuid.MustParse("00000000-0000-0000-0000-000000000001"), 2026, 3); k != "seguidos:00000000-0000-0000-0000-000000000001:2026-W03" {
		t.Errorf("clave: %q", k)
	}
}

// Publicar el resumen es idempotente por semana y va al inbox sin proyecto.
func TestPublishFollowDigestIsIdempotent(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	hub := notify.New(q, nil, nil)
	ev := notify.Event{Kind: notify.KindFollowDigest, Key: notify.FollowDigestKey(users[1].ID, 2026, 52), Targets: []uuid.UUID{users[1].ID},
		Title: "Esta semana, de lo que sigues: 3 lands en 1 tarea", Body: "• «x» en A / b: 3 lands"}
	if ok, err := hub.Publish(ctx, ev); err != nil || !ok {
		t.Fatalf("primera vez: ok=%v err=%v", ok, err)
	}
	if ok, _ := hub.Publish(ctx, ev); ok {
		t.Fatal("la misma semana no avisa dos veces")
	}
	inbox, err := q.ListInbox(ctx, store.ListInboxParams{UserID: users[1].ID, MaxFilas: 50})
	if err != nil || len(inbox) != 1 || inbox[0].Kind != "digest-seguidos" || inbox[0].ProjectID != nil || inbox[0].Href != "" {
		t.Fatalf("inbox: %v %+v", err, inbox)
	}
	if n := dbtest.Avisos(t, q, users[1].ID); n != 0 {
		t.Fatalf("el resumen semanal no cuenta como algo que espera: %d", n)
	}
	if n := dbtest.Avisos(t, q, users[2].ID); n != 0 {
		t.Fatal("nadie más recibe nada")
	}
	if ok, _ := q.HubEventExists(ctx, ev.Key); !ok {
		t.Fatal("la clave queda anotada")
	}
}

// El correo semanal sale enseguida (ya es de toda la semana), respeta «nunca» y explica por qué llega.
func TestFollowDigestMail(t *testing.T) {
	row := store.ListPendingEmailRow{Kind: "digest-seguidos", Urgency: "resumen", Title: "Esta semana, de lo que sigues: 3 lands en 1 tarea",
		Body: "• «x» en A / b: 3 lands", UpdatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}, DisplayName: "Ana", Digest: "dia"}
	row.Category = notify.CatDigest
	subject, body, _ := notify.ComposeForTest(&notify.Mailer{Cfg: notify.MailConfig{BaseURL: "https://hub.example", UnsubKey: []byte("clave de prueba")}}, []store.ListPendingEmailRow{row})
	if !strings.HasPrefix(subject, "jighub: Esta semana") ||
		!strings.Contains(body, "resumen semanal de las cuentas que sigues") || strings.Contains(body, "por excepción") {
		t.Fatalf("correo: %q\n%s", subject, body)
	}
	if !notify.DueForTest(row, time.Now()) {
		t.Error("el resumen semanal sale sin esperar otro día")
	}
	row.Digest = "nunca"
	if notify.DueForTest(row, time.Now()) {
		t.Error("con «nunca» no hay correo")
	}
}

func TestFollowDigestWithNews(t *testing.T) {
	title, body := notify.FollowDigestWithNews(idioma.Con(context.Background(), "es"), "", "", []notify.FollowNews{{Project: "a/b", Topic: "go"}, {Project: "a/c", Announcement: true}})
	if title != "Esta semana, de lo que sigues: 1 proyecto nuevo y 1 anuncio" || body != "• Proyecto nuevo del tema go: a/b\n• Anuncio nuevo en a/c" {
		t.Fatalf("%q %q", title, body)
	}
	if title, body = notify.FollowDigestWithNews(idioma.Con(context.Background(), "es"), "t", "c", nil); title != "t" || body != "c" {
		t.Fatalf("sin novedades no cambia: %q %q", title, body)
	}
}

func TestResumenDeSeguidosConVersiones(t *testing.T) {
	title, body := notify.FollowDigestWithNews(idioma.Con(context.Background(), "es"), "", "", []notify.FollowNews{{Project: "a/b", Version: "v1"}, {Project: "a/c"}, {Project: "a/d", Announcement: true}})
	if title != "Esta semana, de lo que sigues: 1 proyecto nuevo, 1 anuncio y 1 versión nueva" || !strings.Contains(body, "• Versión v1 de a/b") {
		t.Fatalf("resumen: %q %q", title, body)
	}
}
