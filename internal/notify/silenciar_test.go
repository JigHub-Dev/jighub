package notify_test

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// mailbox es un Mailer que anota a qué dirección salió cada correo.
func mailbox(q store.Querier, to *[]string) *notify.Mailer {
	return &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: []byte("clave de prueba")}, Transport: func(addr, _, _, _, _ string) error {
		*to = append(*to, addr)
		return nil
	}}
}

func securityFact(t *testing.T, ctx context.Context, q store.Querier, hub *notify.Hub, u store.User) {
	t.Helper()
	if err := audit.Write(ctx, q, audit.Event{ActorID: u.ID, Action: audit.PasskeyAdded, ResourceKind: "passkey", ResourceID: "intrusa"}); err != nil {
		t.Fatal(err)
	}
	if hub != nil {
		if n, err := hub.PublishSecurity(ctx); err != nil || n != 1 {
			t.Fatalf("avisos publicados: %d (%v)", n, err)
		}
	}
}

func flush(t *testing.T, ctx context.Context, m *notify.Mailer, to *[]string, want ...string) {
	t.Helper()
	*to = nil
	n, err := m.Flush(ctx)
	got := slices.Clone(*to)
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || n != len(want) || !slices.Equal(got, want) {
		t.Fatalf("correos: %d a %v (%v), quería %v", n, got, err, want)
	}
}

func TestSecurityMailCannotBeSilencedFromTheInbox(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	const addr = "ana@ejemplo.test"
	email := addr
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &email}); err != nil {
		t.Fatal(err)
	}
	// Todo apagado: ni inmediatos, ni resumen, ni ningún tipo.
	var off []string
	for _, k := range notify.MailKinds {
		off = append(off, string(k))
	}
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Email: "otra@ejemplo.test", EmailImmediate: false, Digest: "nunca", EmailOffKinds: off}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	var to []string
	m := mailbox(q, &to)
	later := pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}
	for name, silence := range map[string]func(id int64) error{
		"hecho": func(id int64) error {
			return q.MarkNotificationDone(ctx, store.MarkNotificationDoneParams{ID: id, UserID: ana.ID})
		},
		"todo hecho": func(id int64) error {
			return q.MarkNotificationsDone(ctx, store.MarkNotificationsDoneParams{UserID: ana.ID, Ids: []int64{id}})
		},
		"leído": func(id int64) error {
			return q.MarkNotificationSeen(ctx, store.MarkNotificationSeenParams{ID: id, UserID: ana.ID})
		},
		"pospuesto": func(id int64) error {
			return q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: id, UserID: ana.ID, Until: later})
		},
	} {
		securityFact(t, ctx, q, hub, ana)
		// El aviso recién publicado es el primero de la bandeja.
		if err := silence(inboxIDs(t, q, ana)[0]); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Log(name)
		flush(t, ctx, m, &to, addr)
		flush(t, ctx, m, &to)
	}

	// Un aviso normal cerrado sigue sin salir.
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Email: "otra@ejemplo.test", EmailImmediate: true, Digest: "nunca"}); err != nil {
		t.Fatal(err)
	}
	n := newNotice(t, q, p, ana, "incidente 9")
	if err := q.MarkNotificationDone(ctx, store.MarkNotificationDoneParams{ID: n.ID, UserID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	flush(t, ctx, m, &to)
}

func TestSecurityMailGoesToTheAddressThatWasThenInForce(t *testing.T) {
	ctx, q, _, _, users := setup(t)
	ana := users[1]
	const old, next, linked = "ana@ejemplo.test", "intrusa@ejemplo.test", "cuenta-intrusa@ejemplo.test"
	notice := func(a string) {
		t.Helper()
		if err := q.SetNoticeEmail(ctx, store.SetNoticeEmailParams{UserID: ana.ID, Email: a}); err != nil {
			t.Fatal(err)
		}
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	var to []string
	m := mailbox(q, &to)

	// Quitar la dirección antes incluso de que el aviso se publique no lo desvía ni lo pierde.
	notice(old)
	securityFact(t, ctx, q, nil, ana)
	notice("")
	if n, err := hub.PublishSecurity(ctx); err != nil || n != 1 {
		t.Fatalf("avisos publicados: %d (%v)", n, err)
	}
	flush(t, ctx, m, &to, old)

	// Cambiarla tampoco; lo que pasa después del cambio va a la nueva.
	notice(old)
	securityFact(t, ctx, q, hub, ana)
	notice(next)
	flush(t, ctx, m, &to, old)
	securityFact(t, ctx, q, hub, ana)
	flush(t, ctx, m, &to, next)

	// Recibir un correo de cuenta (al vincular un proveedor) no se lleva lo pendiente.
	notice(old)
	securityFact(t, ctx, q, hub, ana)
	account := linked
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &account}); err != nil {
		t.Fatal(err)
	}
	flush(t, ctx, m, &to, old)

	// La purga no olvida una dirección que un aviso sin enviar todavía necesita.
	securityFact(t, ctx, q, hub, ana)
	moved := "ana.nueva@ejemplo.test"
	if err := q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &moved}); err != nil {
		t.Fatal(err)
	}
	if err := hub.PurgeSecurityMails(ctx); err != nil {
		t.Fatal(err)
	}
	flush(t, ctx, m, &to, linked)
}

func TestSecurityMailIsNotCrowdedOutByPendingNotices(t *testing.T) {
	ctx, q, _, p, users := setup(t)
	ana := users[1]
	const addr = "ana@ejemplo.test"
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Email: addr, EmailImmediate: false, Digest: "nunca"}); err != nil {
		t.Fatal(err)
	}
	// Más pendientes que no tocan por correo que el tope de una pasada.
	for i := range 510 {
		key := "incidente " + strconv.Itoa(i) + " " + uuid.NewString()
		newNotice(t, q, p, ana, key)
	}
	hub := notify.New(q, notify.OrgDirectory{Q: q}, nil)
	securityFact(t, ctx, q, hub, ana)
	var to []string
	flush(t, ctx, mailbox(q, &to), &to, addr)
}
