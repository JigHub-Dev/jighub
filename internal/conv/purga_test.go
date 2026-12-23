package conv_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// D28, D87 y D111: cada quien lo suyo; lo ajeno, quien modera y con una segunda persona; lo que uno escribió, nadie mientras la
// moderación lo guarde.
func TestMayPurge(t *testing.T) {
	type f = conv.PurgeFacts
	for _, c := range []struct {
		facts conv.PurgeFacts
		want  conv.PurgeVerdict
	}{
		{f{}, conv.PurgeNever},
		{f{Own: true}, conv.PurgeNow},
		{f{Own: true, Held: true}, conv.PurgeNever},
		{f{Moderator: true, Own: true}, conv.PurgeNow},
		{f{Moderator: true, Own: true, Held: true, Second: true}, conv.PurgeNever},
		{f{Moderator: true}, conv.PurgeNeedsSecond},
		{f{Moderator: true, Second: true}, conv.PurgeNow},
		{f{Moderator: true, Held: true}, conv.PurgeNeedsSecond},
		{f{Moderator: true, Held: true, Second: true}, conv.PurgeNow},
		{f{Moderator: true, Reported: true, Held: true, Second: true}, conv.PurgeNever},
		// Sin el permiso no hay segunda persona que valga.
		{f{Second: true}, conv.PurgeNever},
		// Quien modera y escribió dentro de un texto ajeno.
		{f{Moderator: true, Wrote: true}, conv.PurgeNeedsSecond},
		{f{Moderator: true, Wrote: true, Held: true, Second: true}, conv.PurgeNever},
		{f{Wrote: true}, conv.PurgeNever},
	} {
		if got := conv.MayPurge(c.facts); got != c.want {
			t.Errorf("%+v: %v", c.facts, got)
		}
	}
}

// copies deja una copia del texto de un comentario en cada sitio donde se guarda y devuelve cuántas conservan el texto.
func copies(t *testing.T, e env, c store.ConvComment, secret string) func() []string {
	t.Helper()
	ctx := context.Background()
	p, err := e.q.ProjectByID(ctx, c.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &e.beto.ID, ProjectID: p.ID, Kind: "mention",
		SubjectKind: c.SubjectKind, SubjectKey: c.SubjectKey, CommentID: &c.ID, FromName: "ana", Excerpt: secret}))
	href := "/equipo/" + p.Slug + "/cambio/3#c-" + c.ID.String()
	ev, err := e.q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &p.ID, Kind: "propuesta", Title: "comentó", Body: secret,
		Data: []byte(`{}`), DedupeKey: "propuesta:" + p.ID.String() + ":1:comentario:" + c.ID.String()})
	must(err)
	_, err = e.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: e.beto.ID, ProjectID: &p.ID, EventID: &ev.ID, Kind: "propuesta",
		Urgency: "inmediata", Title: "comentó", Body: secret, Href: href, Detail: []byte(`{}`)})
	must(err)
	hook, err := e.q.InsertWebhook(ctx, store.InsertWebhookParams{OrgID: p.OrgID, ProjectID: &p.ID, Name: "w", Url: "https://example.com/h",
		Format: "json", Events: []string{}, SecretSealed: []byte("x"), Labels: []string{}, Paths: []string{}})
	must(err)
	payload, err := json.Marshal(map[string]any{"data": map[string]any{"comment_id": c.ID.String(), "body": secret}})
	must(err)
	d, err := e.q.InsertDelivery(ctx, store.InsertDeliveryParams{WebhookID: hook.ID, EventID: uuid.New(), EventType: "comment.created", Payload: payload})
	must(err)

	return func() []string {
		t.Helper()
		var left []string
		count := func(name, sql string, args ...any) {
			var n int
			must(e.pool.QueryRow(ctx, sql, args...).Scan(&n))
			if n > 0 {
				left = append(left, name)
			}
		}
		count("aviso", "SELECT count(*) FROM conv_notices WHERE comment_id = $1 AND excerpt <> ''", c.ID)
		count("evento", "SELECT count(*) FROM events WHERE id = $1 AND body <> ''", ev.ID)
		count("bandeja", "SELECT count(*) FROM notifications WHERE href = $1 AND body <> ''", href)
		count("webhook", "SELECT count(*) FROM webhook_deliveries WHERE id = $1 AND payload::text LIKE '%' || $2 || '%'", d.ID, secret)
		return left
	}
}

func writeAndFix(t *testing.T, e env, secret string) (store.ConvComment, []conv.Revision) {
	t.Helper()
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "la clave es " + secret})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EditComment(ctx, c.ID, ana, "ya la quité"); err != nil {
		t.Fatal(err)
	}
	hist, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if err != nil || len(hist) != 1 {
		t.Fatalf("historial: %v %+v", err, hist)
	}
	return c, hist
}

func TestPurgeVersion(t *testing.T) {
	e := setup(t)
	m := &medidor{}
	e.svc.Meter = m
	ctx := context.Background()
	const secret = "hunter2secreto"
	c, hist := writeAndFix(t, e, secret)
	left := copies(t, e, c, secret)
	ana := conv.Purger{UserID: e.ana.ID, Name: "ana"}

	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, conv.Purger{UserID: e.beto.ID, Name: "beto"}); !errors.Is(err, conv.ErrNotAllowed) {
		t.Fatalf("un tercero: %v", err)
	}
	if _, err := e.svc.PurgeVersion(ctx, uuid.New(), c.ID, hist[0].ID, ana); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("desde otro proyecto: %v", err)
	}
	got, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, ana)
	if err != nil {
		t.Fatal(err)
	}
	if want := len("la clave es " + secret); got.Bytes != want || m.devuelto.Load() != int64(want) {
		t.Fatalf("bytes %d, devuelto %d, se esperaban %d", got.Bytes, m.devuelto.Load(), want)
	}
	if l := left(); len(l) != 0 {
		t.Fatalf("quedan copias en %v", l)
	}
	after, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if err != nil || len(after) != 1 || after[0].Raw != "" || after[0].HTML != "" || after[0].PurgedAt == nil || after[0].PurgedBy != "ana" {
		t.Fatalf("la fila debe quedar vacía y marcada: %v %+v", err, after)
	}
	cur, err := e.svc.Comment(ctx, c.ID)
	if err != nil || cur.Body != "ya la quité" {
		t.Fatalf("el texto vigente no se toca: %v %q", err, cur.Body)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, ana); !errors.Is(err, conv.ErrPurged) {
		t.Fatalf("repetir: %v", err)
	}
	if m.devuelto.Load() != int64(got.Bytes) {
		t.Fatalf("la cuota vuelve una sola vez: %d", m.devuelto.Load())
	}
}

// Quien escribió no destruye la prueba de un texto oculto ni de uno reportado.
func TestPurgeVersionHiddenOrReported(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.Purger{UserID: e.ana.ID, Name: "ana"}
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}

	hidden, hh := writeAndFix(t, e, "uno")
	if _, _, err := e.svc.HideComment(ctx, hidden.ID, conv.User(e.beto.ID, "beto"), "spam"); err != nil {
		t.Fatal(err)
	}
	reported, rh := writeAndFix(t, e, "dos")
	if _, err := e.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &e.beto.ID, TargetKind: "comment", TargetID: reported.ID.String(),
		ProjectID: &e.proj.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id  uuid.UUID
		rev int64
	}{{hidden.ID, hh[0].ID}, {reported.ID, rh[0].ID}} {
		if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.id, c.rev, ana); !errors.Is(err, conv.ErrKept) {
			t.Fatalf("quien escribió: %v", err)
		}
	}
	// Lo reportado no lo elimina nadie mientras siga abierto; lo oculto, dos personas.
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, reported.ID, rh[0].ID, mod); !errors.Is(err, conv.ErrReported) {
		t.Fatalf("reportado: %v", err)
	}
	twoPeople(t, e, hidden.ID, hh[0].ID, mod, moderator(t, e, "eva"))
}

// La copia que guardó un borrado es una versión: al eliminarla se va también el texto de la fila.
func TestPurgeVersionOfDeleteCopy(t *testing.T) {
	e := setup(t)
	m := &medidor{}
	e.svc.Meter, e.svc.PurgeEnabled = m, true
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	c, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: "secreto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteComment(ctx, c.ID, ana); err != nil {
		t.Fatal(err)
	}
	hist, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if err != nil || len(hist) != 1 || hist[0].Action != "delete" {
		t.Fatalf("historial: %v %+v", err, hist)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, conv.Purger{UserID: e.ana.ID, Name: "ana"}); err != nil {
		t.Fatal(err)
	}
	cur, err := e.svc.Comment(ctx, c.ID)
	if err != nil || cur.Body != "" {
		t.Fatalf("el texto sigue en la fila: %v %q", err, cur.Body)
	}
	// Vaciar después no devuelve los mismos bytes otra vez.
	if _, _, err := e.svc.Purge(ctx, e.proj.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	if m.devuelto.Load() != int64(len("secreto")) {
		t.Fatalf("devuelto %d", m.devuelto.Load())
	}
}

// backdate deja un borrado con la antigüedad pedida.
func backdate(t *testing.T, e env, id uuid.UUID, age time.Duration) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE conv_comments SET deleted_at = $2 WHERE id = $1", id, time.Now().Add(-age)); err != nil {
		t.Fatal(err)
	}
}

func deleted(t *testing.T, e env, proj conv.Project, body string, age time.Duration) store.ConvComment {
	t.Helper()
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	c, err := e.svc.AddComment(ctx, conv.Subject{Project: proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteComment(ctx, c.ID, ana); err != nil {
		t.Fatal(err)
	}
	backdate(t, e, c.ID, age)
	return c
}

// snapshot es todo lo que una eliminación podría tocar.
func snapshot(t *testing.T, e env) string {
	t.Helper()
	var out string
	err := e.pool.QueryRow(context.Background(), `SELECT concat(
		(SELECT string_agg(concat_ws('|', id, body, held_bytes, purged_at), ',' ORDER BY id) FROM conv_comments),
		(SELECT string_agg(concat_ws('|', id, body, purged_at), ',' ORDER BY id) FROM conv_revisions),
		(SELECT string_agg(concat_ws('|', id, excerpt), ',' ORDER BY id) FROM conv_notices),
		(SELECT string_agg(concat_ws('|', id, body), ',' ORDER BY id) FROM notifications),
		(SELECT string_agg(concat_ws('|', id, body), ',' ORDER BY id) FROM events),
		(SELECT string_agg(concat_ws('|', id, payload::text), ',' ORDER BY id) FROM webhook_deliveries))`).Scan(&out)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const day = 24 * time.Hour

// Apagada (lo que hay por defecto): borrar devuelve la cuota como siempre, el barrido solo cuenta y nada se puede eliminar.
func TestPurgeOffOnlyCounts(t *testing.T) {
	e := setup(t)
	m := &medidor{}
	e.svc.Meter = m
	ctx := context.Background()
	c := deleted(t, e, e.proj, "texto viejo", 90*day)
	left := copies(t, e, c, "texto viejo")
	released := m.devuelto.Load()
	if released != int64(len("texto viejo")) {
		t.Fatalf("apagada, la cuota vuelve al borrar: %d", released)
	}
	before := snapshot(t, e)

	rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Enabled || rep.Comments != 1 || rep.Bytes == 0 || rep.Quota != 0 {
		t.Fatalf("informe: %+v", rep)
	}
	if _, _, err := e.svc.Purge(ctx, e.proj.ID, c.ID); !errors.Is(err, conv.ErrPurgeOff) {
		t.Fatalf("vaciar uno: %v", err)
	}
	if _, err := e.svc.EmptyTrash(ctx, e.proj.ID, uuid.Nil, nil); !errors.Is(err, conv.ErrPurgeOff) {
		t.Fatalf("vaciar todo: %v", err)
	}
	if got := snapshot(t, e); got != before {
		t.Fatalf("apagada no toca nada:\n%s\n%s", before, got)
	}
	if len(left()) != 4 || m.devuelto.Load() != released {
		t.Fatalf("copias %v, devuelto %d", left(), m.devuelto.Load())
	}
	items, err := e.svc.Trash(ctx, e.proj.ID)
	if err != nil || len(items) != 1 || items[0].PurgeAt != nil {
		t.Fatalf("apagada no promete fecha: %v %+v", err, items)
	}
}

// Encendida: a los 30 días se elimina, ni un minuto antes; la cuota vuelve entonces y una sola vez; lo vivo no se toca.
func TestPurgeExpired(t *testing.T) {
	e := setup(t)
	m := &medidor{}
	e.svc.Meter, e.svc.PurgeEnabled = m, true
	ctx := context.Background()
	live, _ := writeAndFix(t, e, "sigue-vivo")
	liveLeft := copies(t, e, live, "sigue-vivo")
	old := deleted(t, e, e.proj, "vencido", 30*day+time.Minute)
	oldLeft := copies(t, e, old, "vencido")
	young := deleted(t, e, e.proj, "reciente", 30*day-time.Minute)
	if m.devuelto.Load() != 0 {
		t.Fatalf("encendida, borrar no devuelve cuota: %d", m.devuelto.Load())
	}

	for range 2 {
		rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil)
		if err != nil || rep.Failed != 0 {
			t.Fatalf("%v %+v", err, rep)
		}
	}
	if got := m.devuelto.Load(); got != int64(len("vencido")) {
		t.Fatalf("devuelto %d", got)
	}
	gone, err := e.svc.Comment(ctx, old.ID)
	if err != nil || gone.Body != "" || !gone.PurgedAt.Valid {
		t.Fatalf("no se eliminó: %v %+v", err, gone)
	}
	if h, err := e.svc.History(ctx, old.ID, e.proj, conv.Viewer{Moderator: true}); err != nil || len(h) != 0 {
		t.Fatalf("historial: %v %+v", err, h)
	}
	if l := oldLeft(); len(l) != 0 {
		t.Fatalf("copias del eliminado en %v", l)
	}
	if y, err := e.svc.Comment(ctx, young.ID); err != nil || y.Body != "reciente" || y.PurgedAt.Valid {
		t.Fatalf("antes de plazo: %v %+v", err, y)
	}
	if l := liveLeft(); len(l) != 4 {
		t.Fatalf("las copias de un texto vivo no se tocan: %v", l)
	}
	if h, err := e.svc.History(ctx, live.ID, e.proj, conv.Viewer{Moderator: true}); err != nil || len(h) != 1 || !strings.Contains(h[0].Raw, "sigue-vivo") {
		t.Fatalf("historial vivo: %v %+v", err, h)
	}
}

// Un borrado con un reporte abierto no se elimina solo.
func TestPurgeExpiredKeepsReported(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	c := deleted(t, e, e.proj, "insulto", 40*day)
	if _, err := e.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &e.beto.ID, TargetKind: "comment", TargetID: c.ID.String(),
		ProjectID: &e.proj.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil)
	if err != nil || rep.Comments != 0 {
		t.Fatalf("%v %+v", err, rep)
	}
	if got, err := e.svc.Comment(ctx, c.ID); err != nil || got.Body != "insulto" {
		t.Fatalf("%v %q", err, got.Body)
	}
}

func report(t *testing.T, e env, q *store.Queries, kind, target string) store.Report {
	t.Helper()
	r, err := q.CreateReport(context.Background(), store.CreateReportParams{ReporterID: &e.beto.ID, TargetKind: kind, TargetID: target,
		ProjectID: &e.proj.ID, Reason: "abuso"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A mano tampoco se vacía lo que tiene un reporte abierto: ni uno, ni todo, ni la descripción de una discusión reportada.
// Resuelto el reporte, sí.
func TestManualPurgeKeepsReported(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	kept := deleted(t, e, e.proj, "insulto", 40*day)
	gone := deleted(t, e, e.proj, "otro", 40*day)
	desc, err := e.q.InsertComment(ctx, store.InsertCommentParams{ProjectID: e.proj.ID, SubjectKind: "discussion", SubjectKey: "7",
		Role: "description", AuthorKind: "user", AuthorID: &e.ana.ID, AuthorName: "ana", Body: "hilo reportado"})
	if err != nil {
		t.Fatal(err)
	}
	backdate(t, e, desc.ID, 40*day)
	if _, err := e.pool.Exec(ctx, "UPDATE conv_comments SET deleted_by_author = true WHERE id = $1", desc.ID); err != nil {
		t.Fatal(err)
	}
	reports := []store.Report{report(t, e, e.q, "comment", kept.ID.String()), report(t, e, e.q, "discussion", e.proj.ID.String()+":7")}

	for _, id := range []uuid.UUID{kept.ID, desc.ID} {
		if _, done, err := e.svc.Purge(ctx, e.proj.ID, id); done || !errors.Is(err, conv.ErrReported) {
			t.Fatalf("vaciar uno: %v %v", done, err)
		}
	}
	got, err := e.svc.EmptyTrash(ctx, e.proj.ID, uuid.Nil, nil)
	if err != nil || got.Comments != 1 || got.Reported != 2 {
		t.Fatalf("vaciar todo: %v %+v", err, got)
	}
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 0 || rep.Failed != 0 {
		t.Fatalf("barrido: %v %+v", err, rep)
	}
	for id, want := range map[uuid.UUID]string{kept.ID: "insulto", desc.ID: "hilo reportado", gone.ID: ""} {
		if c, err := e.svc.Comment(ctx, id); err != nil || c.Body != want {
			t.Fatalf("%v: %q, se esperaba %q", err, c.Body, want)
		}
	}

	for _, r := range reports {
		if _, err := e.q.ResolveReport(ctx, store.ResolveReportParams{ID: r.ID, State: "descartado", Resolution: "sin-accion", ResolvedBy: &e.beto.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, uuid.Nil, nil); err != nil || got.Comments != 2 || got.Reported != 0 {
		t.Fatalf("resuelto: %v %+v", err, got)
	}
}

// waits falla si done llega antes de tiempo: la operación debía estar esperando a la otra transacción.
func waits(t *testing.T, done <-chan error, what string) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("%s no esperó: %v", what, err)
	case <-time.After(300 * time.Millisecond):
	}
}

func finishes(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("se quedó esperando")
		return nil
	}
}

// Carrera: un reporte que se está guardando cuando se pide eliminar (entre pulsar y borrar) se espera y manda. Vale para
// vaciar lo borrado y para quien elimina una versión de su propio texto.
func TestPurgeWaitsForReportInFlight(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	trashed := deleted(t, e, e.proj, "insulto", day)
	edited, hist := writeAndFix(t, e, "otro insulto")
	for _, c := range []struct {
		name  string
		id    uuid.UUID
		purge func() error
		want  error
	}{
		{"vaciar", trashed.ID, func() error { _, _, err := e.svc.Purge(ctx, e.proj.ID, trashed.ID); return err }, conv.ErrReported},
		{"versión", edited.ID, func() error {
			_, err := e.svc.PurgeVersion(ctx, e.proj.ID, edited.ID, hist[0].ID, conv.Purger{UserID: e.ana.ID, Name: "ana"})
			return err
		}, conv.ErrKept},
	} {
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		report(t, e, store.New(tx), "comment", c.id.String())
		done := make(chan error, 1)
		go func() { done <- c.purge() }()
		waits(t, done, c.name)
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := finishes(t, done); !errors.Is(err, c.want) {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	if got, err := e.svc.Comment(ctx, trashed.ID); err != nil || got.Body != "insulto" {
		t.Fatalf("%v %q", err, got.Body)
	}
	if h, err := e.svc.History(ctx, edited.ID, e.proj, conv.Viewer{Moderator: true}); err != nil || len(h) != 1 || h[0].PurgedAt != nil {
		t.Fatalf("la versión reportada sigue: %v %+v", err, h)
	}
}

// pausa detiene la transacción que elimina justo antes de confirmar, al devolver la cuota.
type pausa struct {
	medidor
	dentro, sigue chan struct{}
}

func (p *pausa) Release(context.Context, *store.Queries, uuid.UUID, uuid.UUID, int) error {
	close(p.dentro)
	<-p.sigue
	return nil
}

// Y al revés: un reporte que llega con la eliminación a medias espera a que termine; no se cuela entre la comprobación y el
// borrado.
func TestReportWaitsForPurgeInFlight(t *testing.T) {
	e := setup(t)
	p := &pausa{dentro: make(chan struct{}), sigue: make(chan struct{})}
	e.svc.Meter, e.svc.PurgeEnabled = p, true
	ctx := context.Background()
	c := deleted(t, e, e.proj, "insulto", day)
	sigue := sync.OnceFunc(func() { close(p.sigue) })
	defer sigue()

	purged := make(chan error, 1)
	go func() { _, _, err := e.svc.Purge(ctx, e.proj.ID, c.ID); purged <- err }()
	select {
	case <-p.dentro:
	case err := <-purged:
		t.Fatalf("no llegó a devolver la cuota: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("la eliminación no avanza")
	}
	reported := make(chan error, 1)
	go func() {
		_, err := e.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &e.beto.ID, TargetKind: "comment", TargetID: c.ID.String(),
			ProjectID: &e.proj.ID, Reason: "abuso"})
		reported <- err
	}()
	waits(t, reported, "el reporte")
	sigue()
	if err := finishes(t, purged); err != nil {
		t.Fatal(err)
	}
	if err := finishes(t, reported); err != nil {
		t.Fatal(err)
	}
}

// Vaciar un proyecto no toca el de al lado.
func TestEmptyTrashOnlyItsProject(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	row, err := e.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: e.proj.OrgID, Slug: "acuario"})
	if err != nil {
		t.Fatal(err)
	}
	other := conv.Project{ID: row.ID, OrgID: row.OrgID, OrgSlug: "equipo", Slug: "acuario"}
	mine := deleted(t, e, e.proj, "mío", day)
	theirs := deleted(t, e, other, "ajeno", day)
	if _, _, err := e.svc.Purge(ctx, e.proj.ID, theirs.ID); !errors.Is(err, conv.ErrNotFound) {
		t.Fatalf("eliminar uno de otro proyecto: %v", err)
	}
	got, err := e.svc.EmptyTrash(ctx, e.proj.ID, uuid.Nil, nil)
	if err != nil || got.Comments != 1 || got.Bytes == 0 || got.Reported != 0 {
		t.Fatalf("%v %+v", err, got)
	}
	if got, _ := e.svc.Comment(ctx, mine.ID); got.Body != "" {
		t.Fatalf("no se eliminó el propio: %q", got.Body)
	}
	if got, _ := e.svc.Comment(ctx, theirs.ID); got.Body != "ajeno" {
		t.Fatalf("se tocó el ajeno: %q", got.Body)
	}
}

// En la nube: con el alcance de una organización no se elimina nada de otra, ni a mano ni con el barrido.
func TestPurgeUnderRLS(t *testing.T) {
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	aq := store.New(admin)
	ana, err := aq.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	orgs := map[string]uuid.UUID{}
	projects := map[string]uuid.UUID{}
	comments := map[string]uuid.UUID{}
	for _, slug := range []string{"acme", "bravo"} {
		org, err := aq.UpsertOrg(ctx, store.UpsertOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		p, err := aq.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: slug + ".app", Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		c, err := aq.InsertComment(ctx, store.InsertCommentParams{ProjectID: p.ID, SubjectKind: "land", SubjectKey: "1", Role: "comment",
			AuthorKind: "user", AuthorID: &ana.ID, AuthorName: "ana", Body: "texto de " + slug})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := admin.Exec(ctx, "UPDATE conv_comments SET deleted_at = now() - interval '40 days', deleted_by_author = true WHERE id = $1", c.ID); err != nil {
			t.Fatal(err)
		}
		orgs[slug], projects[slug], comments[slug] = org.ID, p.ID, c.ID
	}
	svc := conv.New(app, store.New(app))
	svc.PurgeEnabled = true
	body := func(slug string) string {
		t.Helper()
		c, err := aq.GetComment(ctx, comments[slug])
		if err != nil {
			t.Fatal(err)
		}
		return c.Body
	}

	acme := rls.WithOrg(ctx, orgs["acme"])
	if _, done, err := svc.Purge(acme, projects["bravo"], comments["bravo"]); done || err != nil {
		t.Fatalf("de otra organización: %v %v", done, err)
	}
	rep, err := svc.PurgeExpired(acme, time.Now(), nil)
	if err != nil || rep.Comments != 1 {
		t.Fatalf("%v %+v", err, rep)
	}
	if body("acme") != "" || body("bravo") != "texto de bravo" {
		t.Fatalf("acme %q, bravo %q", body("acme"), body("bravo"))
	}
	rep, err = svc.PurgeExpired(rls.Maintenance(ctx, "prueba: el barrido"), time.Now(), nil)
	if err != nil || rep.Comments != 1 || body("bravo") != "" {
		t.Fatalf("%v %+v", err, rep)
	}
}

// agentes deja el proyecto a la vista de la organización y pone en el servicio las dos preguntas que responde la capa web.
func agentes(t *testing.T, e env) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE projects SET visibility = 'internal' WHERE id = $1", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	az := authz.New(e.q)
	e.svc.RespondsFor = az.RespondsFor
	e.svc.CanUserRead = func(ctx context.Context, user, project uuid.UUID) bool {
		u, err := e.q.GetUser(ctx, user)
		if err != nil {
			return false
		}
		p, err := e.q.ProjectByID(ctx, project)
		return err == nil && az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p))
	}
}

func member(t *testing.T, e env, user uuid.UUID, role string) {
	t.Helper()
	if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.proj.OrgID, UserID: user, Role: role}); err != nil {
		t.Fatal(err)
	}
}

// agentText es un comentario de un agente con una versión anterior.
func agentText(t *testing.T, e env, bot store.User) (store.ConvComment, int64) {
	t.Helper()
	ctx := context.Background()
	actor := conv.Actor{Kind: "agent", UserID: &bot.ID, Name: bot.Handle}
	c, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, actor, conv.CommentInput{Body: "la clave es zzagente"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EditComment(ctx, c.ID, actor, "ya la quité"); err != nil {
		t.Fatal(err)
	}
	hist, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if err != nil || len(hist) != 1 {
		t.Fatalf("historial: %v %+v", err, hist)
	}
	return c, hist[0].ID
}

// noOwn comprueba que who no gana nada con ese texto: ni ve sus versiones ni las elimina.
func noOwn(t *testing.T, e env, c store.ConvComment, rev int64, who store.User, why string) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{UserID: &who.ID}); !errors.Is(err, conv.ErrNoText) {
		t.Errorf("%s, ver: %v", why, err)
	}
	p := conv.Purger{UserID: who.ID, Name: who.Handle}
	if right, err := e.svc.PurgeRightOf(ctx, c, p); err != nil || right.Can {
		t.Errorf("%s, botón: %+v %v", why, right, err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, rev, p); !errors.Is(err, conv.ErrNotAllowed) && !errors.Is(err, conv.ErrKept) {
		t.Errorf("%s, eliminar: %v", why, err)
	}
}

// own comprueba que who trata el texto como propio: ve sus versiones sin rol asignado a la vista y las elimina.
func own(t *testing.T, e env, c store.ConvComment, rev int64, who store.User, agent string) {
	t.Helper()
	ctx := context.Background()
	if hist, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{UserID: &who.ID}); err != nil || len(hist) != 1 {
		t.Fatalf("%s, ver: %v %+v", who.Handle, err, hist)
	}
	got, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, rev, conv.Purger{UserID: who.ID, Name: who.Handle})
	if err != nil || got.Agent != agent {
		t.Fatalf("%s, eliminar: %v %+v", who.Handle, err, got)
	}
}

// D28: lo de un agente es de quien responde HOY por él, y solo mientras pueda leer el proyecto.
func TestPurgeAgentTextResponsible(t *testing.T) {
	e := setup(t)
	agentes(t, e)
	ctx := context.Background()
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "ayudante", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, rev := agentText(t, e, bot)
	noOwn(t, e, c, rev, e.ana, "responsable sin acceso al proyecto")
	member(t, e, e.ana.ID, "reader")
	noOwn(t, e, c, rev, e.beto, "un tercero")
	own(t, e, c, rev, e.ana, "ayudante")

	// Cambia el responsable: cuenta el de ahora, no el de cuando escribió.
	c, rev = agentText(t, e, bot)
	member(t, e, e.beto.ID, "reader")
	if _, err := e.pool.Exec(ctx, "UPDATE users SET responsible_user_id = $1 WHERE id = $2", e.beto.ID, bot.ID); err != nil {
		t.Fatal(err)
	}
	noOwn(t, e, c, rev, e.ana, "responsable anterior")
	own(t, e, c, rev, e.beto, "ayudante")

	// Un texto que se quedó sin cuenta no se atribuye por el nombre.
	c, rev = agentText(t, e, bot)
	if _, err := e.pool.Exec(ctx, "UPDATE conv_comments SET author_id = NULL WHERE id = $1", c.ID); err != nil {
		t.Fatal(err)
	}
	c.AuthorID = nil
	noOwn(t, e, c, rev, e.beto, "sin cuenta")
}

// De un agente de una organización responde quien hoy puede administrar sus agentes.
func TestPurgeAgentTextOfOrg(t *testing.T) {
	e := setup(t)
	agentes(t, e)
	ctx := context.Background()
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "de-la-casa", DisplayName: "de la casa", ResponsibleOrgID: &e.proj.OrgID})
	if err != nil {
		t.Fatal(err)
	}
	member(t, e, e.ana.ID, "contributor")
	member(t, e, e.beto.ID, "maintainer")
	c, rev := agentText(t, e, bot)
	noOwn(t, e, c, rev, e.ana, "miembro que no administra agentes")
	own(t, e, c, rev, e.beto, "de-la-casa")

	c, rev = agentText(t, e, bot)
	member(t, e, e.beto.ID, "reader")
	noOwn(t, e, c, rev, e.beto, "ya no administra")
}

// Ser responsable no da nada sobre lo oculto ni lo reportado: sigue siendo de quien modera.
func TestPurgeAgentTextHiddenOrReported(t *testing.T) {
	e := setup(t)
	agentes(t, e)
	ctx := context.Background()
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "ayudante", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	member(t, e, e.ana.ID, "reader")
	hidden, hrev := agentText(t, e, bot)
	if _, _, err := e.svc.HideComment(ctx, hidden.ID, conv.User(e.beto.ID, "beto"), "spam"); err != nil {
		t.Fatal(err)
	}
	noOwn(t, e, hidden, hrev, e.ana, "oculto")
	reported, rrev := agentText(t, e, bot)
	if _, err := e.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &e.beto.ID, TargetKind: "comment", TargetID: reported.ID.String(),
		ProjectID: &e.proj.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	noOwn(t, e, reported, rrev, e.ana, "reportado")
}

// Lo que borró un moderador no lo destruye quien lo escribió: ni por versiones, ni vaciando (aunque también modere), ni el
// barrido antes de tiempo. Si no consta quién borró, se trata igual.
func TestModerationDeletionIsKept(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	ana := conv.Purger{UserID: e.ana.ID, Name: "ana"}
	anaMod := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	del := func(id, by uuid.UUID, name string) {
		t.Helper()
		if err := e.svc.DeleteComment(ctx, id, conv.User(by, name)); err != nil {
			t.Fatal(err)
		}
	}
	byMod, h1 := writeAndFix(t, e, "uno")
	del(byMod.ID, e.beto.ID, "beto")
	unknown, h2 := writeAndFix(t, e, "dos")
	del(unknown.ID, e.ana.ID, "ana")
	if _, err := e.pool.Exec(ctx, "UPDATE conv_comments SET deleted_by_author = NULL WHERE id = $1", unknown.ID); err != nil {
		t.Fatal(err)
	}
	own, h3 := writeAndFix(t, e, "tres")
	del(own.ID, e.ana.ID, "ana")

	for _, c := range []struct {
		id  uuid.UUID
		rev int64
	}{{byMod.ID, h1[0].ID}, {unknown.ID, h2[0].ID}} {
		row, err := e.svc.Comment(ctx, c.id)
		if err != nil {
			t.Fatal(err)
		}
		for _, who := range []conv.Purger{ana, anaMod} {
			if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.id, c.rev, who); !errors.Is(err, conv.ErrKept) {
				t.Fatalf("quien escribió (%+v): %v", who, err)
			}
			if right, err := e.svc.PurgeRightOf(ctx, row, who); err != nil || right.Can || !right.Kept {
				t.Fatalf("ofrece eliminar (%+v): %+v %v", who, right, err)
			}
		}
		if _, done, err := e.svc.PurgeBy(ctx, e.proj.ID, c.id, e.ana.ID, nil); done || !errors.Is(err, conv.ErrKept) {
			t.Fatalf("eliminar la fila: %v %v", done, err)
		}
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, own.ID, h3[0].ID, ana); err != nil {
		t.Fatalf("lo que borró quien lo escribió es suyo: %v", err)
	}
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 0 {
		t.Fatalf("el barrido antes de tiempo: %v %+v", err, rep)
	}
	got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.ana.ID, nil)
	if err != nil || got.Comments != 1 || got.Kept != 2 {
		t.Fatalf("vacía quien escribió: %v %+v", err, got)
	}
	// Ni vencido el plazo lo elimina el barrido (D111): hacen falta dos personas.
	backdate(t, e, unknown.ID, conv.PurgeAfter+time.Hour)
	backdate(t, e, byMod.ID, conv.PurgeAfter+time.Hour)
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 0 {
		t.Fatalf("vencido: %v %+v", err, rep)
	}
	if _, done, err := e.svc.Purge(ctx, e.proj.ID, byMod.ID); done || !errors.Is(err, conv.ErrKept) {
		t.Fatalf("sin nadie que lo pida: %v %v", done, err)
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.beto.ID, nil); err != nil || got.Comments != 0 || got.Pending != 2 {
		t.Fatalf("vacía otra persona: %v %+v", err, got)
	}
	eva := moderator(t, e, "eva")
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, eva.UserID, nil); err != nil || got.Comments != 2 || got.Pending != 0 {
		t.Fatalf("la confirma una segunda: %v %+v", err, got)
	}
}

// Sin las columnas que dicen quién borró, no se elimina nada aunque se pida.
func TestEnablePurgeNeedsItsColumns(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := e.svc.EnablePurge(ctx); err != nil || !e.svc.PurgeEnabled {
		t.Fatalf("con la protección: %v", err)
	}
	e.svc.PurgeEnabled = false
	if _, err := e.pool.Exec(ctx, "ALTER TABLE conv_comments DROP COLUMN deleted_by_author"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.EnablePurge(ctx); err == nil || e.svc.PurgeEnabled {
		t.Fatalf("sin la protección: %v %v", err, e.svc.PurgeEnabled)
	}
}

// Nadie elimina versiones de su propio texto reportado, ni la fila: lo hace otra persona que modere.
func TestOwnReportedTextIsKept(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	anaMod := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	c, hist := writeAndFix(t, e, "uno")
	if _, err := e.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &e.beto.ID, TargetKind: "comment", TargetID: c.ID.String(),
		ProjectID: &e.proj.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, anaMod); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("moderando lo suyo: %v", err)
	}
	if err := e.svc.DeleteComment(ctx, c.ID, conv.User(e.ana.ID, "ana")); err != nil {
		t.Fatal(err)
	}
	if _, done, err := e.svc.PurgeBy(ctx, e.proj.ID, c.ID, e.ana.ID, nil); done || !errors.Is(err, conv.ErrKept) {
		t.Fatalf("la fila: %v %v", done, err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.Is(err, conv.ErrReported) {
		t.Fatalf("otra persona que modera, con el reporte abierto: %v", err)
	}
}

// Una edición de moderación guarda lo que había: quien escribió no lo elimina, ni moderando, y el vaciado y el barrido
// esperan su plazo. Lo que edita después es suyo, y marcar una casilla ajena no es moderar.
func TestModerationEditKeepsTheVersionBefore(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	author := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	add := func(body string) uuid.UUID {
		t.Helper()
		c, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	edit := func(id uuid.UUID, who conv.Actor, body string) {
		t.Helper()
		if _, err := e.svc.EditComment(ctx, id, who, body); err != nil {
			t.Fatal(err)
		}
	}
	history := func(id uuid.UUID) []conv.Revision {
		t.Helper()
		h, err := e.svc.History(ctx, id, e.proj, conv.Viewer{Moderator: true})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	id := add("lo que había")
	edit(id, beto, "moderado")
	edit(id, ana, "después")
	hist := history(id)
	row, err := e.svc.Comment(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	right, err := e.svc.PurgeRightOf(ctx, row, author)
	if err != nil || !right.Can || !right.Kept || right.KeptUpTo != hist[0].ID {
		t.Fatalf("derecho: %+v %v", right, err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, id, hist[0].ID, author); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("la de antes de moderar: %v", err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, id, hist[1].ID, author); err != nil {
		t.Fatalf("la de después: %v", err)
	}

	// Borrarlo quien lo escribió no la libera: ni vaciando ni con el barrido antes del plazo de la edición.
	if err := e.svc.DeleteComment(ctx, id, ana); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.ana.ID, nil); err != nil || got.Comments != 0 || got.Kept != 1 {
		t.Fatalf("vaciar: %v %+v", err, got)
	}
	backdate(t, e, id, conv.PurgeAfter+time.Hour)
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 0 {
		t.Fatalf("barrido con la edición sin vencer: %v %+v", err, rep)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE conv_revisions SET at = now() - interval '31 days' WHERE comment_id = $1", id); err != nil {
		t.Fatal(err)
	}
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 1 {
		t.Fatalf("barrido vencida: %v %+v", err, rep)
	}

	// Marcar una casilla en lo ajeno no lo protege.
	task := add("- [ ] con un dato")
	drawn, err := e.svc.Comment(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ToggleTask(ctx, task, beto, 1, int(drawn.Rev)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, task, history(task)[0].ID, author); err != nil {
		t.Fatalf("tras una casilla: %v", err)
	}
}

// Lo oculto se guarda como lo borrado por moderación: quien lo escribió no lo elimina (ni siendo quien modera) y el barrido lo
// deja aunque pase el plazo. Lo mismo dentro de una discusión oculta. Otra persona que modera sí.
func TestHiddenTextIsKept(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	author := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	hidden, hist := writeAndFix(t, e, "uno")
	if _, _, err := e.svc.HideComment(ctx, hidden.ID, beto, "abuso"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `WITH c AS (INSERT INTO discussion_categories (project_id, slug, name) VALUES ($1, 'general', 'General') RETURNING id)
		INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name, hidden) SELECT $1, 7, c.id, 'hilo', $2, 'ana', true FROM c`,
		e.proj.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Register(conv.Kind{Name: "discussion", Label: "discusión", Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/discusiones/" + k },
		Exists: func(context.Context, store.Querier, uuid.UUID, string) (bool, error) { return true, nil }})
	inThread, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "discussion", Key: "7"}, ana, conv.CommentInput{Body: "en el hilo oculto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, hidden.ID, hist[0].ID, author); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("la versión: %v", err)
	}
	for _, id := range []uuid.UUID{hidden.ID, inThread.ID} {
		if err := e.svc.DeleteComment(ctx, id, ana); err != nil {
			t.Fatal(err)
		}
		backdate(t, e, id, conv.PurgeAfter+time.Hour)
		if _, done, err := e.svc.PurgeBy(ctx, e.proj.ID, id, e.ana.ID, nil); done || !errors.Is(err, conv.ErrKept) {
			t.Fatalf("la fila: %v %v", done, err)
		}
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.ana.ID, nil); err != nil || got.Comments != 0 || got.Kept != 2 {
		t.Fatalf("vaciar: %v %+v", err, got)
	}
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 0 || rep.Failed != 0 {
		t.Fatalf("barrido: %v %+v", err, rep)
	}
	items, err := e.svc.Trash(ctx, e.proj.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("%v %+v", err, items)
	}
	for _, it := range items {
		if !it.Hidden || it.PurgeAt != nil {
			t.Errorf("la papelera promete un plazo: %+v", it)
		}
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.beto.ID, nil); err != nil || got.Comments != 0 || got.Pending != 2 {
		t.Fatalf("otra persona que modera: %v %+v", err, got)
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, moderator(t, e, "eva").UserID, nil); err != nil || got.Comments != 2 {
		t.Fatalf("con la segunda: %v %+v", err, got)
	}
}

// Editar en bucle no expulsa la versión de un texto reportado u oculto; sin moderación de por medio se poda como siempre.
func TestEditingDoesNotPushOutHeldVersions(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	edit := func(id uuid.UUID, body string) {
		t.Helper()
		if _, err := e.svc.EditComment(ctx, id, ana, body); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(id uuid.UUID) (n int) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM conv_revisions WHERE comment_id = $1 AND body = 'el insulto'", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, c := range []struct {
		name  string
		act   func(id uuid.UUID)
		stays int
	}{
		{"reportado", func(id uuid.UUID) { report(t, e, e.q, "comment", id.String()) }, 1},
		{"oculto", func(id uuid.UUID) {
			if _, _, err := e.svc.HideComment(ctx, id, conv.User(e.beto.ID, "beto"), "abuso"); err != nil {
				t.Fatal(err)
			}
		}, 1},
		{"sin moderación", func(uuid.UUID) {}, 0},
	} {
		got, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: "hola"})
		if err != nil {
			t.Fatal(err)
		}
		edit(got.ID, "el insulto")
		edit(got.ID, "otra cosa") // «el insulto» es la segunda versión: no la salva ser la primera
		c.act(got.ID)
		for i := range conv.MaxHistory + 1 {
			edit(got.ID, strconv.Itoa(i))
		}
		if n := kept(got.ID); n != c.stays {
			t.Errorf("%s: %d versiones con el texto", c.name, n)
		}
	}
}

// Un cambio de un agente propio no es moderación.
func TestOwnAgentEditIsNotModeration(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ayudante", DisplayName: "ayudante", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	c, hist := writeAndFix(t, e, "uno")
	if _, err := e.svc.EditComment(ctx, c.ID, conv.Actor{Kind: "agent", UserID: &bot.ID, Name: "ayudante"}, "retocado por mi agente"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, conv.Purger{UserID: e.ana.ID, Name: "ana"}); err != nil {
		t.Fatalf("%v", err)
	}
}

// Quien modera y escribió dentro de un texto ajeno no elimina eso mientras esté reportado, oculto o borrado por moderación:
// ni la versión, ni la fila, ni vaciando. Lo anterior a su mano sí, y otra persona que modere, todo.
func TestModeratorWhoWroteInsideCannotPurge(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	other := conv.Purger{UserID: eva.ID, Name: "eva", Moderator: true}
	edit := func(id uuid.UUID, who conv.Actor, body string) {
		t.Helper()
		if _, err := e.svc.EditComment(ctx, id, who, body); err != nil {
			t.Fatal(err)
		}
	}
	// «uno» (de ana), «dos» (de ana), el insulto (de beto) y «limpio»: tres versiones.
	written := func() (store.ConvComment, []conv.Revision) {
		t.Helper()
		c, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: "uno"})
		if err != nil {
			t.Fatal(err)
		}
		edit(c.ID, ana, "dos")
		edit(c.ID, beto, "dos zzinsulto")
		edit(c.ID, ana, "limpio")
		h, err := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
		if err != nil || len(h) != 3 {
			t.Fatalf("historial: %v %+v", err, h)
		}
		row, err := e.svc.Comment(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return row, h
	}

	// Sin nada que guardar, quien modera quita lo que quiera (una clave que él mismo tachó) con una segunda persona.
	carla := moderator(t, e, "carla")
	free, fh := written()
	for _, r := range fh {
		twoPeople(t, e, free.ID, r.ID, mod, other)
	}

	reported, rh := written()
	report(t, e, e.q, "comment", reported.ID.String())
	hidden, hh := written()
	if _, _, err := e.svc.HideComment(ctx, hidden.ID, conv.User(eva.ID, "eva"), "abuso"); err != nil {
		t.Fatal(err)
	}
	removed, _ := written()
	if err := e.svc.DeleteComment(ctx, removed.ID, beto); err != nil {
		t.Fatal(err)
	}
	mh, err := e.svc.History(ctx, removed.ID, e.proj, conv.Viewer{Moderator: true})
	if err != nil || len(mh) != 4 {
		t.Fatalf("historial del borrado: %v %+v", err, mh)
	}
	for _, c := range []struct {
		name string
		row  store.ConvComment
		h    []conv.Revision
	}{{"reportado", reported, rh}, {"oculto", hidden, hh}, {"borrado", removed, mh}} {
		if c.name == "reportado" { // con el reporte abierto no lo elimina nadie
			for _, r := range c.h {
				if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.row.ID, r.ID, other); !errors.Is(err, conv.ErrReported) {
					t.Errorf("reportado, otra persona: %v", err)
				}
				if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.row.ID, r.ID, mod); !errors.Is(err, conv.ErrKept) {
					t.Errorf("reportado, quien escribió dentro: %v", err)
				}
			}
			continue
		}
		right, err := e.svc.PurgeRightOf(ctx, c.row, mod)
		if err != nil || !right.Kept || !right.Allows(c.h[0].ID) {
			t.Fatalf("%s, derecho: %+v %v", c.name, right, err)
		}
		for _, r := range c.h[1:] {
			if right.Allows(r.ID) {
				t.Errorf("%s: ofrece la versión %d", c.name, r.ID)
			}
			if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.row.ID, r.ID, mod); !errors.Is(err, conv.ErrKept) {
				t.Errorf("%s, versión %d: %v", c.name, r.ID, err)
			}
		}
		twoPeople(t, e, c.row.ID, c.h[0].ID, mod, other) // lo anterior a su mano
		// Lo que escribió no lo confirma él: hace falta otra.
		if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.row.ID, c.h[2].ID, other); !errors.Is(err, conv.ErrNeedsSecond) {
			t.Errorf("%s, pedir: %v", c.name, err)
		}
		if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.row.ID, c.h[2].ID, mod); !errors.Is(err, conv.ErrKept) {
			t.Errorf("%s, confirmar quien escribió: %v", c.name, err)
		}
		if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.row.ID, c.h[2].ID, carla); err != nil {
			t.Errorf("%s, confirmar una tercera: %v", c.name, err)
		}
	}
	if _, done, err := e.svc.PurgeBy(ctx, e.proj.ID, removed.ID, e.beto.ID, nil); done || !errors.Is(err, conv.ErrKept) {
		t.Fatalf("la fila por su id: %v %v", done, err)
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.beto.ID, nil); err != nil || got.Comments != 0 || got.Kept != 1 {
		t.Fatalf("eliminar todo: %v %+v", err, got)
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, eva.ID, nil); err != nil || got.Comments != 0 || got.Pending != 1 {
		t.Fatalf("vacía otra persona: %v %+v", err, got)
	}
	if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, carla.UserID, nil); err != nil || got.Comments != 1 || got.Pending != 0 {
		t.Fatalf("la confirma una tercera: %v %+v", err, got)
	}
}
