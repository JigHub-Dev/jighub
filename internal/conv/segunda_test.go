package conv_test

// D111: eliminar para siempre un texto ajeno pide una segunda persona.

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// moderator crea otra persona que modera.
func moderator(t *testing.T, e env, handle string) conv.Purger {
	t.Helper()
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return conv.Purger{UserID: u.ID, Name: handle, Moderator: true}
}

// twoPeople pide con first y confirma con second.
func twoPeople(t *testing.T, e env, comment uuid.UUID, revision int64, first, second conv.Purger) conv.PurgedVersion {
	t.Helper()
	ctx := context.Background()
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, comment, revision, first); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("pedir (%s): %v", first.Name, err)
	}
	got, err := e.svc.PurgeVersion(ctx, e.proj.ID, comment, revision, second)
	if err != nil {
		t.Fatalf("confirmar (%s): %v", second.Name, err)
	}
	return got
}

// onlyModerators deja como personas con permiso las que se dicen.
func onlyModerators(e env, ids ...uuid.UUID) {
	e.svc.Moderators = func(context.Context, uuid.UUID) ([]uuid.UUID, error) { return ids, nil }
}

func ageRequests(t *testing.T, e env, age time.Duration) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), "UPDATE purge_requests SET requested_at = $1, alone_since = CASE WHEN alone_since IS NOT NULL THEN $1::timestamptz END", time.Now().Add(-age)); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, e env, sql string, args ...any) (n int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// intact falla si la versión ya no tiene texto.
func intact(t *testing.T, e env, revision int64) {
	t.Helper()
	if count(t, e, "SELECT count(*) FROM conv_revisions WHERE id = $1 AND body <> '' AND purged_at IS NULL", revision) != 1 {
		t.Fatal("la versión ya no está entera")
	}
}

func TestForeignVersionNeedsASecondPerson(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	const secret = "clave-zz123"
	c, hist := writeAndFix(t, e, secret)
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	eva := moderator(t, e, "eva")

	var pending *conv.PurgePending
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || !pending.New || !pending.AloneFrom.IsZero() {
		t.Fatalf("pedir: %v %+v", err, pending)
	}
	intact(t, e, hist[0].ID)
	// Repetirlo no lo confirma ni duplica la petición ni los avisos, pase el tiempo que pase.
	ageRequests(t, e, 2*conv.PurgeWait)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || pending.New {
		t.Fatalf("la misma persona: %v %+v", err, pending)
	}
	intact(t, e, hist[0].ID)
	// Ni un agente, ni con permiso.
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-de-beto", DisplayName: "bot", ResponsibleUserID: &e.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, conv.Purger{UserID: bot.ID, Name: bot.Handle, Moderator: true}); !errors.Is(err, conv.ErrNotAllowed) {
		t.Fatalf("un agente confirma: %v", err)
	}
	intact(t, e, hist[0].ID)
	for kind, want := range map[string]int{conv.NoticePurgeRequest: 1, conv.NoticePurgeConfirm: 0} {
		if n := count(t, e, "SELECT count(*) FROM conv_notices WHERE kind = $1 AND excerpt = ''", kind); n != want {
			t.Errorf("avisos %s: %d", kind, n)
		}
	}

	got, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, eva)
	if err != nil || got.AskedBy != "beto" {
		t.Fatalf("confirmar: %v %+v", err, got)
	}
	// El rastro dice quién y cuándo, nunca qué decía.
	if n := count(t, e, `SELECT count(*) FROM purge_requests WHERE requested_by = $1 AND confirmed_by = $2 AND confirmed_at IS NOT NULL AND done_at IS NOT NULL`, e.beto.ID, eva.UserID); n != 1 {
		t.Fatalf("rastro: %d", n)
	}
	if n := count(t, e, "SELECT count(*) FROM purge_requests r WHERE r::text LIKE '%' || $1 || '%'", secret); n != 0 {
		t.Fatal("el rastro lleva el texto")
	}
}

// Sin nadie más con permiso: 7 días con quien lo escribió avisado. Quien escribió no cuenta como segunda persona.
func TestLoneModeratorWaitsSevenDays(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, hist := writeAndFix(t, e, "uno")
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	onlyModerators(e, e.ana.ID, e.beto.ID)

	var pending *conv.PurgePending
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || pending.AloneFrom.IsZero() {
		t.Fatalf("pedir: %v %+v", err, pending)
	}
	if count(t, e, "SELECT count(*) FROM conv_notices WHERE kind = 'purge_request' AND recipient_user_id = $1", e.ana.ID) != 1 {
		t.Fatal("no se avisó a quien escribió")
	}
	ageRequests(t, e, conv.PurgeWait-time.Hour)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("antes del plazo: %v", err)
	}
	intact(t, e, hist[0].ID)

	ageRequests(t, e, conv.PurgeWait+time.Hour)
	// El reporte de quien lo escribió lo retiene; cerrarlo quien quiere eliminar no le deja.
	rep, err := e.q.CreateReport(ctx, store.CreateReportParams{ReporterID: &e.ana.ID, TargetKind: "comment", TargetID: c.ID.String(), ProjectID: &e.proj.ID, Reason: "abuso"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.Is(err, conv.ErrReported) {
		t.Fatalf("reportado: %v", err)
	}
	if _, err := e.q.ResolveReport(ctx, store.ResolveReportParams{ID: rep.ID, State: "descartado", Resolution: "sin-accion", ResolvedBy: &e.beto.ID}); err != nil {
		t.Fatal(err)
	}
	// Cerrarlo quien pide no le quita la vía para siempre: la espera empieza otra vez desde el cierre.
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || time.Until(pending.AloneFrom) < conv.PurgeWait-time.Hour {
		t.Fatalf("cerrado por quien pide: %v %+v", err, pending)
	}
	intact(t, e, hist[0].ID)
	if _, err := e.pool.Exec(ctx, "UPDATE reports SET resolved_at = $2 WHERE id = $1", rep.ID, time.Now().Add(-conv.PurgeWait-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); err != nil {
		t.Fatalf("pasado el plazo: %v", err)
	}
	if count(t, e, "SELECT count(*) FROM purge_requests WHERE done_at IS NOT NULL AND confirmed_by IS NULL") != 1 {
		t.Fatal("rastro de quien estaba solo")
	}
}

// La espera cuenta desde que quien pidió se quedó sola: pedir con más gente y quitarla después no la salta.
func TestWaitCountsFromBeingAlone(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, hist := writeAndFix(t, e, "uno")
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	eva := moderator(t, e, "eva")
	onlyModerators(e, e.beto.ID, eva.UserID)
	var pending *conv.PurgePending
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || !pending.AloneFrom.IsZero() {
		t.Fatalf("pedir: %v %+v", err, pending)
	}
	ageRequests(t, e, 2*conv.PurgeWait)
	onlyModerators(e, e.beto.ID)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || !pending.New || time.Until(pending.AloneFrom) < conv.PurgeWait-time.Hour {
		t.Fatalf("recién sola: %v %+v", err, pending)
	}
	intact(t, e, hist[0].ID)
	ageRequests(t, e, conv.PurgeWait+time.Hour)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); err != nil {
		t.Fatalf("pasado el plazo: %v", err)
	}
}

// Un administrador de la instalación confirma, pero no quita la vía de la espera.
func TestInstanceAdminDoesNotRemoveTheWait(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, hist := writeAndFix(t, e, "uno")
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	admin := moderator(t, e, "admin")
	onlyModerators(e, e.beto.ID, admin.UserID)
	e.svc.LocalModerators = func(context.Context, uuid.UUID) ([]uuid.UUID, error) { return []uuid.UUID{e.beto.ID}, nil }
	var pending *conv.PurgePending
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || pending.AloneFrom.IsZero() {
		t.Fatalf("pedir: %v %+v", err, pending)
	}
	intact(t, e, hist[0].ID)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, admin); err != nil {
		t.Fatalf("confirma el administrador: %v", err)
	}
}

// Editar en bucle no poda la versión que tiene una eliminación pedida.
func TestPruneKeepsRequestedVersion(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, _ := writeAndFix(t, e, "uno")
	ana := conv.User(e.ana.ID, "ana")
	edit := func(body string) {
		t.Helper()
		if _, err := e.svc.EditComment(ctx, c.ID, ana, body); err != nil {
			t.Fatal(err)
		}
	}
	edit("tercera")
	rows, err := e.q.ListRevisions(ctx, c.ID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("historial: %v %+v", err, rows)
	}
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, rows[1].ID, mod); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatal(err)
	}
	for i := range conv.MaxHistory + 5 {
		edit("vuelta " + strconv.Itoa(i))
	}
	intact(t, e, rows[1].ID)
}

// La petición de quien ya no tiene permiso no vale como primera firma.
func TestRequestOfSomeoneWithoutPermissionIsReplaced(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, hist := writeAndFix(t, e, "uno")
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	eva, carla := moderator(t, e, "eva"), moderator(t, e, "carla")
	onlyModerators(e, e.beto.ID, eva.UserID, carla.UserID)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatal(err)
	}
	onlyModerators(e, eva.UserID, carla.UserID)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, eva); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("con la petición de quien perdió el permiso: %v", err)
	}
	intact(t, e, hist[0].ID)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, carla); err != nil {
		t.Fatal(err)
	}
}

// Lo que otra persona borró no lo elimina una sola por ninguna vía: ni el barrido, ni el id, ni «eliminar todo».
func TestRemovedCommentNeedsASecondPerson(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	c, _ := writeAndFix(t, e, "uno")
	if err := e.svc.DeleteComment(ctx, c.ID, conv.User(e.beto.ID, "beto")); err != nil {
		t.Fatal(err)
	}
	backdate(t, e, c.ID, 3*conv.PurgeAfter)
	eva := moderator(t, e, "eva")
	if rep, err := e.svc.PurgeExpired(ctx, time.Now(), nil); err != nil || rep.Comments != 0 {
		t.Fatalf("barrido: %v %+v", err, rep)
	}
	for range 2 {
		if _, done, err := e.svc.PurgeBy(ctx, e.proj.ID, c.ID, e.beto.ID, nil); done || !errors.Is(err, conv.ErrNeedsSecond) {
			t.Fatalf("por su id: %v %v", done, err)
		}
		if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, e.beto.ID, nil); err != nil || got.Comments != 0 || got.Pending != 1 {
			t.Fatalf("todo: %v %+v", err, got)
		}
	}
	items, err := e.svc.Trash(ctx, e.proj.ID)
	if err != nil || len(items) != 1 || items[0].PurgeAt != nil {
		t.Fatalf("la papelera no promete plazo: %v %+v", err, items)
	}
	var asked string
	_, done, err := e.svc.PurgeBy(ctx, e.proj.ID, c.ID, eva.UserID, func(_ context.Context, _ store.Querier, _ store.ConvComment, _ []uuid.UUID, _ int64, by string) error {
		asked = by
		return nil
	})
	if err != nil || !done || asked != "beto" {
		t.Fatalf("confirmar: %v %v %q", done, err, asked)
	}
}

// Un agente no pide ni confirma, por ninguna vía del servicio: si pudiera dejar la primera firma, quien responde por él se
// confirmaría solo. Quien pidió no confirma repitiendo; otra cuenta de persona sí.
func TestAgentNeitherAsksNorConfirms(t *testing.T) {
	e := setup(t)
	e.svc.PurgeEnabled = true
	ctx := context.Background()
	c, hist := writeAndFix(t, e, "uno")
	gone, _ := writeAndFix(t, e, "dos")
	mod := conv.Purger{UserID: e.beto.ID, Name: "beto", Moderator: true}
	eva := moderator(t, e, "eva")
	if err := e.svc.DeleteComment(ctx, gone.ID, conv.User(e.beto.ID, "beto")); err != nil {
		t.Fatal(err)
	}
	var bots []conv.Purger
	for handle, responsible := range map[string]uuid.UUID{"bot-de-beto": e.beto.ID, "bot-de-eva": eva.UserID} {
		u, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: handle, DisplayName: handle, ResponsibleUserID: &responsible})
		if err != nil {
			t.Fatal(err)
		}
		bots = append(bots, conv.Purger{UserID: u.ID, Name: handle, Moderator: true})
	}
	refused := func(when string) {
		t.Helper()
		for _, bot := range bots {
			if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, bot); !errors.Is(err, conv.ErrNotAllowed) {
				t.Errorf("%s, %s, versión: %v", when, bot.Name, err)
			}
			if _, done, err := e.svc.PurgeBy(ctx, e.proj.ID, gone.ID, bot.UserID, nil); done || !errors.Is(err, conv.ErrNotAllowed) {
				t.Errorf("%s, %s, por id: %v %v", when, bot.Name, done, err)
			}
			if got, err := e.svc.EmptyTrash(ctx, e.proj.ID, bot.UserID, nil); got.Comments != 0 || !errors.Is(err, conv.ErrNotAllowed) {
				t.Errorf("%s, %s, todo: %v %+v", when, bot.Name, err, got)
			}
		}
		intact(t, e, hist[0].ID)
	}

	refused("sin pedir")
	if n := count(t, e, "SELECT count(*) FROM purge_requests"); n != 0 {
		t.Fatalf("un agente dejó una petición: %d", n)
	}
	var pending *conv.PurgePending
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.As(err, &pending) || !pending.New {
		t.Fatalf("la primera firma es la de quien responde, no la del agente: %v", err)
	}
	if _, _, err := e.svc.PurgeBy(ctx, e.proj.ID, gone.ID, mod.UserID, nil); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("pedir el retirado: %v", err)
	}
	refused("con lo pedido")
	if n := count(t, e, "SELECT count(*) FROM purge_requests WHERE done_at IS NULL AND cancelled_at IS NULL AND confirmed_by IS NULL AND requested_by = $1", mod.UserID); n != 2 {
		t.Fatalf("siguen abiertas: %d", n)
	}
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, mod); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("quien pidió, otra vez: %v", err)
	}
	intact(t, e, hist[0].ID)
	if _, err := e.svc.PurgeVersion(ctx, e.proj.ID, c.ID, hist[0].ID, eva); err != nil {
		t.Fatalf("otra persona: %v", err)
	}
}

// Editar en bucle por encima de lo que escribió otra persona no expulsa su texto del historial.
func TestForeignEditsDoNotPushOutTheWritersText(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	c, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: "hola"})
	if err != nil {
		t.Fatal(err)
	}
	edit := func(who conv.Actor, body string) {
		t.Helper()
		if _, err := e.svc.EditComment(ctx, c.ID, who, body); err != nil {
			t.Fatal(err)
		}
	}
	edit(ana, "lo que escribí")
	edit(ana, "y lo corregí")
	edit(beto, "pisado")
	edit(ana, "lo vuelvo a decir")
	edit(beto, "pisado otra vez")
	for i := range conv.MaxHistory + 2 {
		edit(beto, strconv.Itoa(i))
	}
	for _, text := range []string{"y lo corregí", "lo vuelvo a decir"} {
		if count(t, e, "SELECT count(*) FROM conv_revisions WHERE comment_id = $1 AND body = $2", c.ID, text) != 1 {
			t.Errorf("se perdió %q", text)
		}
	}
}

// Quien escribió no restaura lo que ocultó otra persona (para eliminarlo después); lo que ocultó él, sí.
func TestWriterCannotRestoreWhatAnotherHid(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	c, _ := writeAndFix(t, e, "uno")
	if _, _, err := e.svc.HideComment(ctx, c.ID, conv.User(e.beto.ID, "beto"), "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ShowComment(ctx, c.ID, e.ana.ID); !errors.Is(err, conv.ErrOwnRestore) {
		t.Fatalf("quien escribió: %v", err)
	}
	if prev, err := e.svc.ShowComment(ctx, c.ID, e.beto.ID); err != nil || prev == nil {
		t.Fatalf("quien ocultó: %v", err)
	}
	if _, _, err := e.svc.HideComment(ctx, c.ID, conv.User(e.ana.ID, "ana"), "spam"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ShowComment(ctx, c.ID, e.ana.ID); err != nil {
		t.Fatalf("lo que ocultó él: %v", err)
	}
}

// Lo que quien escribió puede reportar: que otra persona lo editara, ocultara o borrara.
func TestTouchedByOthers(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")
	add := func() uuid.UUID {
		t.Helper()
		c, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "3"}, ana, conv.CommentInput{Body: "mío"})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	touched := func(id uuid.UUID) bool {
		t.Helper()
		c, err := e.svc.Comment(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.svc.TouchedByOthers(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	edited, hidden, removed, mine := add(), add(), add(), add()
	if _, err := e.svc.EditComment(ctx, edited, beto, "cambiado"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.HideComment(ctx, hidden, beto, "spam"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteComment(ctx, removed, beto); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EditComment(ctx, mine, ana, "lo cambio yo"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uuid.UUID]bool{edited: true, hidden: true, removed: true, mine: false} {
		if got := touched(id); got != want {
			t.Errorf("%v: %v, se esperaba %v", id, got, want)
		}
	}
}
