package callado_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/callado"
	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/push"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// pasan es lo único que llega desde un proyecto silenciado. Se repite aquí a propósito: dejar pasar un tipo más en la regla
// hace fallar la prueba hasta que alguien lo diga también aquí.
var pasan = []string{"mencion", "mention", "seguridad", "clave", "caducidad", "acceso", "sancion", "apelacion-resuelta", "bloqueo-org",
	"retirada", "retirada-resuelta", "reporte-revisado", "purge_request"}

// noticeKinds son todos los tipos de notifications: las constantes de internal/notify, los que otros paquetes escriben con su
// nombre y uno que todavía no existe.
func noticeKinds(t *testing.T) []string {
	t.Helper()
	kinds := []string{"recordatorio", "webhook-pausado", "espejo-fallido", "en-espera", "importacion-retirada", "ofrecimiento", "tipo-que-aun-no-existe"}
	files, err := filepath.Glob("../notify/*.go")
	if err != nil {
		t.Fatal(err)
	}
	decl := regexp.MustCompile(`(?m)^(?:const|\t)\s*Kind\w+(?:\s+Kind)?\s*=\s*"([^"]+)"`)
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range decl.FindAllStringSubmatch(string(src), -1) {
			kinds = append(kinds, m[1])
			found++
		}
	}
	if found < 50 {
		t.Fatalf("solo %d tipos leídos de internal/notify: la prueba ya no los encuentra", found)
	}
	slices.Sort(kinds)
	return slices.Compact(kinds)
}

type phone struct{ sent []string }

func (p *phone) Send(_ context.Context, s push.Subscription, _ []byte) error {
	p.sent = append(p.sent, s.Endpoint)
	return nil
}

// got es por dónde le llegó algo a una persona.
type got struct{ inbox, events, badge, mail, push bool }

func TestDeUnProyectoSilenciadoSoloLleganLasMenciones(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	// ana tiene el proyecto en silencio; bea, igual en todo lo demás, no: lo que a bea no le llega no prueba nada de ana.
	var users []store.User
	for i, h := range []string{"ana", "bea"} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO notification_prefs (user_id, email, email_immediate, digest) VALUES ($1, $2, true, 'hora')`, u.ID, h+"@ejemplo.test")
		session := []byte{byte(i + 1)}
		exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 day')`, session, u.ID)
		exec(`INSERT INTO push_devices (user_id, session_token_hash, endpoint, p256dh, auth, broken, review, mentions, questions, agent_stuck,
			swarm_stall, limits, agent_idle, queue_drained) VALUES ($1, $2, $3, '\x01', '\x01', true, true, true, true, true, true, true, true, true)`, u.ID, session, h)
		exec(`INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason) VALUES ($1, 'issue', '1', $2, 'subscribed', 'manual')`, p.ID, u.ID)
		users = append(users, u)
	}
	ana, bea := users[0], users[1]
	if err := q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: ana.ID, ProjectID: p.ID, Level: string(notify.LevelSilent)}); err != nil {
		t.Fatal(err)
	}
	var question uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO agent_questions (project_id, agent, owner, question, expires_at) VALUES ($1, 'robot', $2, '¿sigo?', now() + interval '1 day') RETURNING id`,
		p.ID, ana.ID).Scan(&question); err != nil {
		t.Fatal(err)
	}

	read := tapado.Lecturas(store.New(pool)) // por aquí leen la web y la API
	var mails []string
	mailer := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: "https://hub.test", UnsubKey: []byte("clave de prueba")},
		Transport: func(to, _, _, _, _ string) error { mails = append(mails, to); return nil }}
	key, err := push.Derive([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	devices, err := push.New(pool, q, key, "https://hub.test")
	if err != nil {
		t.Fatal(err)
	}
	ring := &phone{}
	devices.Sender, devices.Margin = ring, 0

	arrives := func(conv bool) map[uuid.UUID]got {
		t.Helper()
		out := map[uuid.UUID]got{}
		now := time.Now()
		for _, u := range users {
			var g got
			if conv {
				list, err := read.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &u.ID, Limit: 50})
				if err != nil {
					t.Fatal(err)
				}
				since := store.ListNoticesSinceParams{UserID: u.ID, MaxRows: 50}
				since.Since.Valid, since.Until.Valid, since.Until.Time = true, true, now.Add(time.Hour)
				events, err := read.ListNoticesSince(ctx, since)
				if err != nil {
					t.Fatal(err)
				}
				g.inbox, g.events = len(list) > 0, len(events) > 0
			} else {
				list, err := read.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
				if err != nil {
					t.Fatal(err)
				}
				since := store.ListNotificationsSinceParams{UserID: u.ID, MaxRows: 50}
				since.Since.Valid, since.Until.Valid, since.Until.Time = true, true, now.Add(time.Hour)
				events, err := read.ListNotificationsSince(ctx, since)
				if err != nil {
					t.Fatal(err)
				}
				g.inbox, g.events = len(list) > 0, len(events) > 0
			}
			badge, err := read.PendingForBadge(ctx, store.PendingForBadgeParams{UserID: u.ID, Tope: 50})
			if err != nil {
				t.Fatal(err)
			}
			g.badge = len(badge) > 0
			out[u.ID] = g
		}
		mails, ring.sent = nil, nil
		if _, err := mailer.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := devices.Flush(ctx); err != nil {
			t.Fatal(err)
		}
		for _, u := range users {
			g := out[u.ID]
			g.mail, g.push = slices.Contains(mails, u.Handle+"@ejemplo.test"), slices.Contains(ring.sent, u.Handle)
			out[u.ID] = g
		}
		return out
	}
	reset := func() {
		t.Helper()
		exec(`DELETE FROM notifications`)
		exec(`DELETE FROM conv_notices`)
		exec(`DELETE FROM auth_throttle`)
		exec(`UPDATE push_devices SET seen_until = now() - interval '1 hour', next_at = now() - interval '1 minute'`)
	}
	mailed, rang := 0, 0
	check := func(kind string, conv bool) {
		t.Helper()
		res := arrives(conv)
		a, b := res[ana.ID], res[bea.ID]
		if !b.inbox || !b.events {
			t.Errorf("%s: sin silencio no está en la bandeja (%+v): la prueba no lo vigila", kind, b)
		}
		want := got{}
		if slices.Contains(pasan, kind) {
			want = b
		}
		if a != want {
			t.Errorf("%s con el proyecto en silencio: llega %+v, quería %+v (sin silencio %+v)", kind, a, want, b)
		}
		if b.mail {
			mailed++
		}
		if b.push {
			rang++
		}
	}

	for _, kind := range noticeKinds(t) {
		reset()
		subject := "asunto"
		switch kind {
		case "pregunta":
			subject = "pregunta " + question.String()
		case "cola-agentes":
			subject = "cola-sin-tareas"
		}
		for _, u := range users {
			exec(`INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href, detail, created_at, updated_at)
				VALUES ($1, $2, $3, 'inmediata', $4, 'titulo', '/equipo/jig', jsonb_build_object('te_espera', 'true', 'proyectos', jsonb_build_array($5::text)),
				now() - interval '1 minute', now() - interval '1 minute')`, u.ID, p.ID, kind, subject, p.ID.String())
		}
		check(kind, false)
	}

	var constraint string
	if err := pool.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'conv_notices_kind_check'`).Scan(&constraint); err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`'([a-z_]+)'`).FindAllStringSubmatch(constraint, -1)
	if len(matches) < 15 {
		t.Fatalf("tipos de la conversación: %s", constraint)
	}
	for _, m := range matches {
		reset()
		for _, u := range users {
			exec(`INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name, excerpt, mail_pending, created_at)
				VALUES ($1, $2, $3, 'issue', '1', '@carmen', 'texto', true, now() - interval '1 minute')`, u.ID, p.ID, m[1])
		}
		check(m[1], true)
	}
	// Sin silencio tienen que haber salido por correo y por teléfono: si no, las comprobaciones de arriba no dirían nada.
	if mailed < 60 || rang < 15 {
		t.Errorf("sin silencio solo salieron %d tipos por correo y %d por teléfono", mailed, rang)
	}
}

type levels []store.ProjectSubscription

func (l levels) ListUserSubscriptions(context.Context, uuid.UUID) ([]store.ProjectSubscription, error) {
	return l, nil
}

// Un proyecto silenciado con mucho movimiento no deja sin sitio en la lista a lo de los demás.
func TestLoSilenciadoNoEscondeLoDeLosDemas(t *testing.T) {
	ctx := context.Background()
	muted, other := uuid.New(), uuid.New()
	q := levels{{ProjectID: muted, Level: "silencio"}, {ProjectID: other, Level: "excepciones"}}
	all := append(slices.Repeat([]uuid.UUID{muted}, 500), other, other, other)
	rows, err := callado.List(ctx, q, uuid.New(), 2, func(n int32) ([]uuid.UUID, error) {
		return slices.Clone(all[:min(int(n), len(all))]), nil
	}, func(p uuid.UUID) (*uuid.UUID, string) { return &p, "incidente" })
	if err != nil || !slices.Equal(rows, []uuid.UUID{other, other}) {
		t.Fatalf("lista: %v %v", rows, err)
	}
	counts, err := callado.Counts(10, func(n int32) ([]store.PendingForBadgeRow, error) {
		if n <= 500 {
			return []store.PendingForBadgeRow{{ProjectID: &muted, Kind: "incidente", Total: int64(n), Silenced: true}}, nil
		}
		return []store.PendingForBadgeRow{{ProjectID: &muted, Kind: "incidente", Total: 500, Silenced: true}, {ProjectID: &other, Kind: "incidente", Total: 3}}, nil
	})
	if err != nil || len(counts) != 1 || counts[0].Total != 3 {
		t.Fatalf("contador: %+v %v", counts, err)
	}
}
