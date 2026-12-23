package notify_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func ids(n int) []uuid.UUID {
	out := make([]uuid.UUID, n)
	for i := range out {
		out[i] = uuid.New()
	}
	return out
}

func TestPlanIsByException(t *testing.T) {
	u := ids(4) // 0 dueño, 1 miembro en «excepciones», 2 miembro en «todo», 3 miembro en «silencio»
	who := notify.Who{
		Members: u, Approvers: u[:1], Responsible: u[1:2],
		Level: map[uuid.UUID]notify.Level{u[0]: notify.LevelExceptions, u[1]: notify.LevelExceptions, u[2]: notify.LevelAll, u[3]: notify.LevelSilent},
		Muted: map[uuid.UUID]bool{},
	}
	p := store.Project{ID: uuid.New()}
	got := func(k notify.Kind, targets ...uuid.UUID) []notify.Delivery {
		return notify.Plan(notify.Event{Project: p, Kind: k, Task: "t", Actor: "a", Targets: targets}, who)
	}
	if d := got(notify.KindApproval); len(d) != 1 || d[0].User != u[0] || d[0].Urgency != notify.Immediate {
		t.Fatalf("la aprobación debe ir solo a quien aprueba: %+v", d)
	}
	if d := got(notify.KindLand); len(d) != 1 || d[0].User != u[2] || d[0].Urgency != notify.Summary || d[0].Group == "" {
		t.Fatalf("un land solo llega como resumen a «todo»: %+v", d)
	}
	if d := got(notify.KindIncident); len(d) != 3 { // responsable + miembros que no están en silencio
		t.Fatalf("el incidente llega al responsable y a los no silenciados, una vez: %+v", d)
	}
	if d := got(notify.KindRevert); len(d) != 1 || d[0].User != u[1] {
		t.Fatalf("la reversión va a quien responde por el agente: %+v", d)
	}
	if d := got(notify.KindMention, u[3]); len(d) != 1 || d[0].User != u[3] {
		t.Fatalf("una mención llega incluso en silencio: %+v", d)
	}
	who.Responsible = nil
	if d := got(notify.KindConcern); len(d) != 1 || d[0].User != u[0] {
		t.Fatalf("sin responsable conocido, el reparo va a quien administra: %+v", d)
	}
}

func setup(t *testing.T) (context.Context, store.Querier, store.Organization, store.Project, []store.User) {
	t.Helper()
	_, ctx, q, org, p, users := setupPool(t)
	return ctx, q, org, p, users
}

func setupPool(t *testing.T) (*pgxpool.Pool, context.Context, store.Querier, store.Organization, store.Project, []store.User) {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	var users []store.User
	for i, h := range []string{"carmen", "ana", "bea"} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: strings.ToUpper(h[:1]) + h[1:]})
		if err != nil {
			t.Fatal(err)
		}
		role := "contributor"
		if i == 0 {
			role = "owner"
		}
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		// Cada una responde por los agentes que entran en jig con su nombre porque alguien lo vinculó, no por llamarse igual.
		if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{h}, UserID: u.ID, CreatedBy: u.ID}); err != nil {
			t.Fatal(err)
		}
		users = append(users, u)
	}
	return pool, ctx, q, org, p, users
}

func TestPublishIsIdempotentAndGroupsLandsByTask(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	if err := q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: users[1].ID, ProjectID: p.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, nil, nil)
	for i := 1; i <= 3; i++ {
		ok, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: uint64(10 + i), Actor: "bot", Task: "migrar auth", Title: "land", Key: "land:p:" + string(rune('a'+i))})
		if err != nil || !ok {
			t.Fatalf("land %d: ok=%v err=%v", i, ok, err)
		}
	}
	if ok, _ := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: 11, Actor: "bot", Task: "migrar auth", Title: "land", Key: "land:p:" + string(rune('a'+1))}); ok {
		t.Fatal("publicar dos veces lo mismo no debe contar")
	}
	inbox, err := q.ListInbox(ctx, store.ListInboxParams{UserID: users[1].ID, IncluirHechas: false, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 1 || inbox[0].Count != 3 || !strings.Contains(inbox[0].Title, "3 lands de la tarea «migrar auth»") {
		t.Fatalf("los tres lands de la tarea deben ser un solo resumen: %+v", inbox)
	}
	if n, _ := q.CountOpenNotifications(ctx, users[2].ID); n != 0 {
		t.Fatal("quien está en «excepciones» no recibe lands")
	}
}

func TestIncidentNotifiesOnceAndClosing(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	hub := notify.New(q, nil, nil)
	ev := notify.Event{Project: p, Kind: notify.KindIncident, Subject: "incidente 2", Title: "Incidente abierto", Key: "incidente:p:2"}
	for i := 0; i < 2; i++ {
		_, _ = hub.Publish(ctx, ev)
	}
	for _, u := range users {
		if n, _ := q.CountOpenNotifications(ctx, u.ID); n != 1 {
			t.Fatalf("%s debe tener 1 aviso del incidente, tiene %d", u.Handle, n)
		}
	}
	_, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindIncidentClosed, Subject: "incidente 2", Title: "Cerrado", Key: "incidente-cerrado:p:2", Resolves: notify.KindIncident})
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := q.CountOpenNotifications(ctx, users[0].ID); n != 0 {
		t.Fatal("cerrar el incidente cierra su aviso")
	}
}

func TestMailerSendsImmediateAndHoldsDigests(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	hub := notify.New(q, nil, nil)
	_ = q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: users[0].ID, ProjectID: p.ID, Level: "todo"})
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: users[0].ID, Email: "carmen@ejemplo.test", EmailImmediate: true, Digest: "dia"}); err != nil {
		t.Fatal(err)
	}
	_, _ = hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindApproval, Subject: "A3", Title: "A3 espera aprobación", Href: "/equipo/jig/aprobaciones", Key: "ap:3"})
	_, _ = hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: 5, Actor: "bot", Task: "x", Title: "land", Key: "land:5"})
	var sent []string
	now := time.Now()
	m := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: []byte("clave de prueba")}, Transport: func(to, subj, body, _, _ string) error {
		sent = append(sent, to+"|"+subj+"|"+body)
		return nil
	}, Now: func() time.Time { return now }}
	n, err := m.Flush(ctx)
	if err != nil || n != 1 || len(sent) != 1 {
		t.Fatalf("n=%d err=%v sent=%v", n, err, sent)
	}
	if !strings.Contains(sent[0], "https://hub.test/equipo/jig/aprobaciones?de_aviso=1") || strings.Contains(sent[0], "lands") {
		t.Fatalf("el correo inmediato lleva el enlace y no el resumen de lands:\n%s", sent[0])
	}
	if n, _ := m.Flush(ctx); n != 0 {
		t.Fatal("no se reenvía lo ya enviado")
	}
	now = now.Add(25 * time.Hour)
	if n, _ := m.Flush(ctx); n != 1 {
		t.Fatal("pasado un día, el resumen sale")
	}
	off := &notify.Mailer{Q: q, Cfg: notify.MailConfig{}, Transport: func(string, string, string, string, string) error {
		t.Fatal("con el correo apagado no se envía")
		return nil
	}}
	if n, _ := off.Flush(ctx); n != 0 {
		t.Fatal("apagado")
	}
}

// Quien pulsó «Observar» en un proyecto público recibe lo mismo que un miembro aunque no lo sea (capa de comunidad); quien solo
// guardó un nivel en sus avisos, sin observar, no.
func TestWatchersWhoAreNotMembersGetSummaries(t *testing.T) {
	ctx, q, org, _, _ := setup(t)
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "abierto", Name: "abierto", JigdProject: "abierto", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "dani", DisplayName: "Dani"})
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetWatch(ctx, store.SetWatchParams{UserID: watcher.ID, ProjectID: p.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: quiet.ID, ProjectID: p.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, nil, nil)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: 7, Actor: "bot", Task: "migrar", Title: "land", Key: "land:p:7"}); err != nil {
		t.Fatal(err)
	}
	inbox := func(u store.User) []store.ListInboxRow {
		rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, IncluirHechas: false, MaxFilas: 50})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if rows := inbox(watcher); len(rows) != 1 || rows[0].Count != 1 {
		t.Fatalf("el observador debe recibir el resumen del land: %+v", rows)
	}
	if rows := inbox(quiet); len(rows) != 0 {
		t.Fatalf("quien no observó ni es miembro no recibe nada: %+v", rows)
	}
	// «Nada» deja de avisar de todo salvo menciones.
	if err := q.SetWatch(ctx, store.SetWatchParams{UserID: watcher.ID, ProjectID: p.ID, Level: "silencio"}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindIncident, Subject: "incidente 9", Title: "Incidente abierto", Key: "incidente:p:9"}); err != nil {
		t.Fatal(err)
	}
	if rows := inbox(watcher); len(rows) != 1 { // solo el resumen de antes
		t.Fatalf("en silencio no hay avisos de incidentes: %+v", rows)
	}
}

func TestProposalNoticesExceptAndCoalesce(t *testing.T) {
	ctx, q, _, p, users := setup(t) // carmen es dueño (aprueba), ana y bea no
	hub := notify.New(q, nil, nil)
	ev := func(key, title string, except ...uuid.UUID) notify.Event {
		return notify.Event{Project: p, Kind: notify.KindProposal, Subject: "propuesta #3", Title: title, Key: key, Except: except, Coalesce: true}
	}
	// Sin destinatarios explícitos va a quien aprueba, pero nunca a quien lo causó.
	if _, err := hub.Publish(ctx, ev("c:1", "primero", users[0].ID)); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.CountOpenNotifications(ctx, users[0].ID); n != 0 {
		t.Fatalf("quien causó el evento no recibe aviso, tiene %d", n)
	}
	// Dos comentarios seguidos suman a un mismo aviso abierto, con el texto más nuevo.
	if _, err := hub.Publish(ctx, ev("c:2", "segundo")); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Publish(ctx, ev("c:3", "tercero")); err != nil {
		t.Fatal(err)
	}
	inbox, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: users[0].ID, MaxFilas: 50})
	if len(inbox) != 1 || inbox[0].Count != 2 || inbox[0].Title != "tercero" {
		t.Fatalf("un aviso por hilo: %+v", inbox)
	}
	// Tras marcarlo hecho, el siguiente abre uno nuevo.
	if err := q.MarkNotificationDone(ctx, store.MarkNotificationDoneParams{ID: inbox[0].ID, UserID: users[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Publish(ctx, ev("c:4", "cuarto")); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.CountOpenNotifications(ctx, users[0].ID); n != 1 {
		t.Fatalf("tras cerrarlo, un aviso nuevo: %d", n)
	}
}

// baseCoja falla al guardar el aviso de una persona o al leer un resumen abierto.
type baseCoja struct {
	store.Querier
	sinAviso   uuid.UUID
	sinLectura bool
}

func (b baseCoja) InsertNotification(ctx context.Context, p store.InsertNotificationParams) (store.Notification, error) {
	if p.UserID == b.sinAviso {
		return store.Notification{}, errors.New("base caída")
	}
	return b.Querier.InsertNotification(ctx, p)
}

func (b baseCoja) GetOpenDigest(ctx context.Context, p store.GetOpenDigestParams) (store.Notification, error) {
	if b.sinLectura {
		return store.Notification{}, errors.New("base caída")
	}
	return b.Querier.GetOpenDigest(ctx, p)
}

func TestElFalloDeUnaPersonaNoDejaSinAvisoALasDemas(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	hub := notify.New(baseCoja{Querier: q, sinAviso: users[1].ID}, nil, nil)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindMention, Targets: []uuid.UUID{users[1].ID, users[2].ID}, Title: "mención", Key: "m:1"}); err != nil {
		t.Fatal(err)
	}
	inbox, err := q.ListInbox(ctx, store.ListInboxParams{UserID: users[2].ID, MaxFilas: 10})
	if err != nil || len(inbox) != 1 {
		t.Fatalf("la segunda persona se queda sin aviso: %+v (%v)", inbox, err)
	}
}

func TestSinLeerElResumenAbiertoNoSeReescribe(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	if err := q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: users[1].ID, ProjectID: p.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	land := func(hub *notify.Hub, key string, tx uint64) {
		t.Helper()
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: tx, Actor: "bot", Task: "login", Title: "land", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	land(notify.New(q, nil, nil), "l:1", 1)
	land(notify.New(q, nil, nil), "l:2", 2)
	land(notify.New(baseCoja{Querier: q, sinLectura: true}, nil, nil), "l:3", 3)
	inbox, err := q.ListInbox(ctx, store.ListInboxParams{UserID: users[1].ID, MaxFilas: 10})
	if err != nil || len(inbox) != 1 || !strings.Contains(inbox[0].Title, "2 lands") {
		t.Fatalf("la cuenta del resumen se perdió: %+v (%v)", inbox, err)
	}
}
