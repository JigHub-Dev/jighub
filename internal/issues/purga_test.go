package issues_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// D28: el título viejo se va de todos los «renamed» que lo repiten; solo lo pide quien abrió el issue o quien modera.
func TestPurgeTitle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	const secret = "zzclave en el título"
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: secret})
	if err != nil {
		t.Fatal(err)
	}
	// Va, vuelve y vuelve a irse: el título queda repetido en tres cambios.
	for _, title := range []string{"limpio", secret, "definitivo"} {
		if err := e.svc.SetTitle(ctx, e.cp, i.Number, ana, title); err != nil {
			t.Fatal(err)
		}
	}
	author := conv.Purger{UserID: e.ana.ID, Name: "ana"}
	old, err := e.svc.OldTitles(ctx, e.cp, i.Number)
	if err != nil || len(old) != 2 {
		t.Fatalf("títulos anteriores: %v %+v", err, old)
	}
	var target issues.OldTitle
	for _, o := range old {
		if o.Title == secret {
			target = o
		}
	}

	third := conv.Purger{UserID: e.bot.ID, Name: "otro"}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, target.Event, target.Field, third); !errors.Is(err, conv.ErrNotAllowed) {
		t.Fatalf("un tercero: %v", err)
	}
	got, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, target.Event, target.Field, author)
	if err != nil || got.Bytes != len(secret) {
		t.Fatalf("%v %+v", err, got)
	}
	var left int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM conv_events WHERE data::text LIKE '%zzclave%'").Scan(&left); err != nil || left != 0 {
		t.Fatalf("quedan %d cambios con el título: %v", left, err)
	}
	now, err := e.svc.Get(ctx, e.cp, i.Number)
	if err != nil || now.Title != "definitivo" {
		t.Fatalf("el título actual no se toca: %v %q", err, now.Title)
	}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, target.Event, target.Field, author); !errors.Is(err, conv.ErrPurged) {
		t.Fatalf("repetir: %v", err)
	}
}

// El título vigente no es una versión: para eliminarlo hay que cambiarlo antes.
func TestPurgeCurrentTitle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "uno"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTitle(ctx, e.cp, i.Number, ana, "dos"); err != nil {
		t.Fatal(err)
	}
	var event int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_events WHERE kind = 'renamed'").Scan(&event); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.PurgeTitle(ctx, e.cp, i.Number, event, "to", conv.Purger{UserID: e.ana.ID, Name: "ana"})
	if !errors.Is(err, issues.ErrCurrentTitle) {
		t.Fatalf("título vigente: %v", err)
	}
}

// Eliminar lo de un issue que llegó por un traslado alcanza las copias que quedaron en el origen: la versión con la que llegó,
// lo borrado y los títulos. Y lo que borró un moderador en el destino no lo destruye desde el origen quien lo escribió.
func TestPurgeReachesTransferOrigin(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	author := conv.Purger{UserID: e.ana.ID, Name: "ana"}
	mod, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.conv.PurgeEnabled = true
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		must(e.pool.QueryRow(ctx, sql, args...).Scan(&n))
		return n
	}
	const title = "zzclave en el título"
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: title, Body: "descripción"})
	must(err)
	must(e.svc.SetTitle(ctx, e.cp, i.Number, ana, "otro"))
	must(e.svc.SetTitle(ctx, e.cp, i.Number, ana, title))
	sub := issues.Subject(e.cp, i.Number)
	ids := map[string]uuid.UUID{}
	for _, body := range []string{"zzeditada", "zzborrada", "zzmoderada"} {
		c, err := e.conv.AddComment(ctx, sub, ana, conv.CommentInput{Body: body})
		must(err)
		ids[body] = c.ID
	}
	res, err := e.svc.Transfer(ctx, e.cp, i.Number, ocp, ana)
	must(err)
	moved := func(body string) (id uuid.UUID) {
		t.Helper()
		must(e.pool.QueryRow(ctx, "SELECT id FROM conv_comments WHERE project_id = $1 AND body = $2", ocp.ID, body).Scan(&id))
		return id
	}
	left := func(text string) int {
		return count("SELECT (SELECT count(*) FROM conv_comments WHERE body = $1) + (SELECT count(*) FROM conv_revisions WHERE body = $1)", text)
	}

	// La versión con la que llegó, eliminada en el destino.
	edited := moved("zzeditada")
	_, err = e.conv.EditComment(ctx, edited, ana, "ya está")
	must(err)
	hist, err := e.conv.History(ctx, edited, ocp, conv.Viewer{Moderator: true})
	must(err)
	_, err = e.conv.PurgeVersion(ctx, ocp.ID, edited, hist[0].ID, author)
	must(err)
	if n := left("zzeditada"); n != 0 {
		t.Fatalf("quedan %d copias de la versión", n)
	}

	// Lo que borra un moderador en el destino se guarda también en el origen.
	gone := moved("zzmoderada")
	must(e.conv.DeleteComment(ctx, gone, conv.User(mod.ID, "eva")))
	hist, err = e.conv.History(ctx, ids["zzmoderada"], e.cp, conv.Viewer{Moderator: true})
	must(err)
	if _, err := e.conv.PurgeVersion(ctx, e.cp.ID, ids["zzmoderada"], hist[len(hist)-1].ID, author); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("desde el origen: %v", err)
	}
	_, err = e.pool.Exec(ctx, "UPDATE conv_comments SET deleted_at = now() - interval '31 days' WHERE id = $1", ids["zzmoderada"])
	must(err)
	if _, err := e.conv.PurgeExpired(ctx, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM conv_comments WHERE id = $1 AND purged_at IS NULL", ids["zzmoderada"]); n != 1 {
		t.Fatal("el barrido eliminó el original de lo que borró la moderación antes de tiempo")
	}

	// Lo borrado por quien lo escribió se va de los dos sitios.
	own := moved("zzborrada")
	must(e.conv.DeleteComment(ctx, own, ana))
	if _, done, err := e.conv.PurgeBy(ctx, ocp.ID, own, e.ana.ID, nil); err != nil || !done {
		t.Fatalf("eliminar: %v %v", done, err)
	}
	if n := left("zzborrada"); n != 0 {
		t.Fatalf("quedan %d copias de lo borrado", n)
	}

	// El título que se elimina en el destino se va también de la historia del origen.
	must(e.svc.SetTitle(ctx, ocp, res.Issue.Number, ana, "definitivo"))
	old, err := e.svc.OldTitles(ctx, ocp, res.Issue.Number)
	must(err)
	if len(old) != 1 || old[0].Title != title {
		t.Fatalf("títulos anteriores: %+v", old)
	}
	_, err = e.svc.PurgeTitle(ctx, ocp, res.Issue.Number, old[0].Event, old[0].Field, author)
	must(err)
	if n := count("SELECT count(*) FROM conv_events WHERE data::text LIKE '%zzclave%'"); n != 0 {
		t.Fatalf("quedan %d cambios con el título", n)
	}
}

// Si otra persona cambia el título, quien abrió el issue no elimina el que había, ni moderando; quien modera sí.
func TestModerationRenameKeepsTheTitle(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "insulto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTitle(ctx, e.cp, i.Number, conv.User(eva.ID, "eva"), "moderado"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTitle(ctx, e.cp, i.Number, ana, "final"); err != nil {
		t.Fatal(err)
	}
	author := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	kept, err := e.svc.KeptTitles(ctx, e.cp, i.Number, author)
	if err != nil || !kept["insulto"] || kept["moderado"] {
		t.Fatalf("guardados: %v %v", kept, err)
	}
	old, err := e.svc.OldTitles(ctx, e.cp, i.Number)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range old {
		_, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, o.Event, o.Field, author)
		switch {
		case o.Title == "insulto" && !errors.Is(err, conv.ErrKept):
			t.Fatalf("el de antes de moderar: %v", err)
		case o.Title == "moderado" && err != nil:
			t.Fatalf("el que puso quien moderó: %v", err)
		}
		if o.Title == "insulto" {
			purgeTitleByTwo(t, e, i.Number, o, conv.Purger{UserID: eva.ID, Name: "eva", Moderator: true}, second(t, e, "leo"))
		}
	}
}

// Si la moderación vacía la descripción, volver a pegar el mismo texto no la libera. Y lo que cambia mi agente no es
// moderación.
func TestModerationEmptiesTheDescription(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "asunto", Body: "zzinsulto"})
	if err != nil {
		t.Fatal(err)
	}
	sub := issues.Subject(e.cp, i.Number)
	describe := func(who conv.Actor, body string) {
		t.Helper()
		if err := e.conv.SetDescription(ctx, sub, who, body); err != nil {
			t.Fatal(err)
		}
	}
	describe(conv.User(eva.ID, "eva"), "")
	describe(ana, "zzinsulto")
	describe(ana, "limpio")
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_comments WHERE role = 'description'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	hist, err := e.conv.History(ctx, id, e.cp, conv.Viewer{Moderator: true})
	if err != nil || len(hist) != 2 {
		t.Fatalf("%v %+v", err, hist)
	}
	author := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	if _, err := e.conv.PurgeVersion(ctx, e.cp.ID, id, hist[0].ID, author); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("la versión de antes de moderar: %v", err)
	}

	// El título que cambió mi agente («robot» responde ante ana) no queda guardado.
	if err := e.svc.SetTitle(ctx, e.cp, i.Number, conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}, "del agente"); err != nil {
		t.Fatal(err)
	}
	if kept, err := e.svc.KeptTitles(ctx, e.cp, i.Number, author); err != nil || len(kept) != 0 {
		t.Fatalf("guardados: %v %v", kept, err)
	}
}

// Ocultar el original de un comentario ya trasladado oculta también la copia, y mostrarlo la devuelve.
func TestHidingReachesTheTransferredCopy(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	dst, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "asunto"})
	if err != nil {
		t.Fatal(err)
	}
	orig, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), ana, conv.CommentInput{Body: "zzreportado"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Transfer(ctx, e.cp, i.Number, conv.Project{ID: dst.ID, OrgID: e.cp.OrgID, OrgSlug: "equipo", Slug: "otro"}, ana); err != nil {
		t.Fatal(err)
	}
	var cp uuid.UUID
	if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_comments WHERE project_id = $1 AND body = 'zzreportado'", dst.ID).Scan(&cp); err != nil {
		t.Fatal(err)
	}
	hidden := func() bool {
		t.Helper()
		h, err := e.conv.IsHidden(ctx, cp)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if _, changed, err := e.conv.HideComment(ctx, orig.ID, conv.User(e.ana.ID, "ana"), "abuso"); err != nil || !changed || !hidden() {
		t.Fatalf("ocultar: %v %v", changed, err)
	}
	if prev, err := e.conv.ShowComment(ctx, orig.ID, uuid.Nil); err != nil || prev == nil || hidden() {
		t.Fatalf("mostrar: %v %v", prev, err)
	}
}

func moderator(t *testing.T, e env, handle string) (store.User, conv.Purger) {
	t.Helper()
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: handle, DisplayName: handle})
	if err != nil {
		t.Fatal(err)
	}
	return u, conv.Purger{UserID: u.ID, Name: handle, Moderator: true}
}

func oldTitle(t *testing.T, e env, number int, title string) issues.OldTitle {
	t.Helper()
	old, err := e.svc.OldTitles(context.Background(), e.cp, number)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range old {
		if o.Title == title {
			return o
		}
	}
	t.Fatalf("no está el título %q en %+v", title, old)
	return issues.OldTitle{}
}

func describe(t *testing.T, e env, number int, who conv.Actor, body string) {
	t.Helper()
	if err := e.conv.SetDescription(context.Background(), issues.Subject(e.cp, number), who, body); err != nil {
		t.Fatal(err)
	}
}

func description(t *testing.T, e env, number int) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), "SELECT id FROM conv_comments WHERE project_id = $1 AND role = 'description' AND subject_key = $2",
		e.cp.ID, strconv.Itoa(number)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func reportComment(t *testing.T, e env, q *store.Queries, id uuid.UUID) {
	t.Helper()
	if _, err := q.CreateReport(context.Background(), store.CreateReportParams{ReporterID: &e.ana.ID, TargetKind: "comment", TargetID: id.String(),
		ProjectID: &e.cp.ID, Reason: "abuso"}); err != nil {
		t.Fatal(err)
	}
}

// Quien modera y puso un título o escribió en la descripción de otra persona no lo elimina mientras esté reportada; otra
// persona que modere sí. Lo primero que se escribe en una descripción vacía no deja versión y también cuenta.
func TestModeratorWhoWroteTitleOrDescriptionCannotPurge(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	evaUser, eva := moderator(t, e, "eva")
	_, leo := moderator(t, e, "leo")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "asunto"})
	if err != nil {
		t.Fatal(err)
	}
	actor := conv.User(evaUser.ID, "eva")
	for _, c := range []struct {
		who   conv.Actor
		title string
	}{{ana, "mejor asunto"}, {actor, "zzinsulto"}, {ana, "final"}} {
		if err := e.svc.SetTitle(ctx, e.cp, i.Number, c.who, c.title); err != nil {
			t.Fatal(err)
		}
	}
	describe(t, e, i.Number, actor, "zzinsulto en la descripción")
	describe(t, e, i.Number, ana, "limpia")
	id := description(t, e, i.Number)
	if _, _, err := e.conv.HideComment(ctx, id, ana, "abuso"); err != nil {
		t.Fatal(err)
	}

	hist, err := e.conv.History(ctx, id, e.cp, conv.Viewer{Moderator: true})
	if err != nil || len(hist) != 1 {
		t.Fatalf("historial: %v %+v", err, hist)
	}
	if _, err := e.conv.PurgeVersion(ctx, e.cp.ID, id, hist[0].ID, eva); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("la descripción: %v", err)
	}
	insult := oldTitle(t, e, i.Number, "zzinsulto")
	kept, err := e.svc.KeptTitles(ctx, e.cp, i.Number, eva)
	if err != nil || !kept["zzinsulto"] || kept["asunto"] {
		t.Fatalf("guardados: %v %v", kept, err)
	}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, insult.Event, insult.Field, eva); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("el título que puso: %v", err)
	}
	// Con la descripción oculta, quien abrió el issue tampoco elimina ninguno.
	before := oldTitle(t, e, i.Number, "asunto")
	author := conv.Purger{UserID: e.ana.ID, Name: "ana", Moderator: true}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, before.Event, before.Field, author); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("quien abrió: %v", err)
	}
	// Lo anterior a su mano lo elimina quien modera con otra persona; lo que escribió, dos que no sean ella.
	purgeTitleByTwo(t, e, i.Number, before, eva, leo)
	zoe := second(t, e, "zoe")
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, insult.Event, insult.Field, leo); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("pedir: %v", err)
	}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, insult.Event, insult.Field, eva); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("confirmar quien lo escribió: %v", err)
	}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, insult.Event, insult.Field, zoe); err != nil {
		t.Fatalf("otra persona: %v", err)
	}
	if _, err := e.conv.PurgeVersion(ctx, e.cp.ID, id, hist[0].ID, leo); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("descripción, pedir: %v", err)
	}
	if _, err := e.conv.PurgeVersion(ctx, e.cp.ID, id, hist[0].ID, zoe); err != nil {
		t.Fatalf("otra persona, descripción: %v", err)
	}
}

// Lo que quien modera escribió antes de un traslado sigue contando en la copia.
func TestModeratorWroteBeforeTheTransfer(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	evaUser, eva := moderator(t, e, "eva")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "asunto"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), ana, conv.CommentInput{Body: "uno"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.conv.EditComment(ctx, c.ID, conv.User(evaUser.ID, "eva"), "zzinsulto"); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, i.Number, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	var cp uuid.UUID
	if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_comments WHERE project_id = $1 AND role = 'comment'", ocp.ID).Scan(&cp); err != nil {
		t.Fatalf("copia en #%d: %v", res.Issue.Number, err)
	}
	if _, err := e.conv.EditComment(ctx, cp, ana, "limpio"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.conv.HideComment(ctx, cp, ana, "abuso"); err != nil {
		t.Fatal(err)
	}
	hist, err := e.conv.History(ctx, cp, ocp, conv.Viewer{Moderator: true})
	if err != nil || len(hist) != 1 {
		t.Fatalf("historial: %v %+v", err, hist)
	}
	if _, err := e.conv.PurgeVersion(ctx, ocp.ID, cp, hist[0].ID, eva); !errors.Is(err, conv.ErrKept) {
		t.Fatalf("en la copia: %v", err)
	}
}

// inFlight corre purge con la transacción de hold abierta: tiene que esperarla y ver lo que dejó.
func inFlight(t *testing.T, e env, what string, hold func(q *store.Queries), purge func() error, want error) {
	t.Helper()
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	hold(store.New(tx))
	done := make(chan error, 1)
	go func() { done <- purge() }()
	select {
	case err := <-done:
		t.Fatalf("%s: no esperó: %v", what, err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: se quedó esperando", what)
	}
}

// Un cambio de título de moderación, o un reporte, que se está guardando cuando quien abrió el issue elimina un título se
// espera y manda.
func TestPurgeTitleWaitsForModerationInFlight(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	author := conv.Purger{UserID: e.ana.ID, Name: "ana"}
	for _, c := range []struct {
		name string
		hold func(q *store.Queries, number int)
	}{
		{"cambio de título", func(q *store.Queries, number int) {
			n := int32(number)
			if _, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: e.cp.ID, Number: n}); err != nil {
				t.Fatal(err)
			}
			if _, err := q.SetIssueTitle(ctx, store.SetIssueTitleParams{ProjectID: e.cp.ID, Number: n, Title: "moderado"}); err != nil {
				t.Fatal(err)
			}
			if _, err := q.InsertEvent(ctx, store.InsertEventParams{ProjectID: e.cp.ID, SubjectKind: "issue", SubjectKey: strconv.Itoa(number),
				Kind: "renamed", ActorKind: "user", ActorName: "eva", Data: []byte(`{"from":"dos","to":"moderado"}`)}); err != nil {
				t.Fatal(err)
			}
		}},
		{"reporte", func(q *store.Queries, number int) { reportComment(t, e, q, description(t, e, number)) }},
	} {
		i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "zzinsulto", Body: "texto"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.SetTitle(ctx, e.cp, i.Number, ana, "dos"); err != nil {
			t.Fatal(err)
		}
		old := oldTitle(t, e, i.Number, "zzinsulto")
		inFlight(t, e, c.name, func(q *store.Queries) { c.hold(q, i.Number) }, func() error {
			_, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, old.Event, old.Field, author)
			return err
		}, conv.ErrKept)
		oldTitle(t, e, i.Number, "zzinsulto")
	}
}

// Eliminar el original de un comentario trasladado espera a que termine de ocultarse su copia.
func TestPurgeOriginalWaitsForHidingTheCopy(t *testing.T) {
	e := setup(t)
	e.conv.PurgeEnabled = true
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "asunto"})
	if err != nil {
		t.Fatal(err)
	}
	orig, err := e.conv.AddComment(ctx, issues.Subject(e.cp, i.Number), ana, conv.CommentInput{Body: "zzinsulto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Transfer(ctx, e.cp, i.Number, ocp, ana); err != nil {
		t.Fatal(err)
	}
	var cp uuid.UUID
	if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_comments WHERE project_id = $1 AND role = 'comment'", ocp.ID).Scan(&cp); err != nil {
		t.Fatal(err)
	}
	// Lo mismo que HideComment sobre la copia: bloquea su fila y la oculta.
	inFlight(t, e, "ocultar la copia", func(q *store.Queries) {
		row, err := q.LockComment(ctx, cp)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := q.InsertConvHidden(ctx, store.InsertConvHiddenParams{ProjectID: row.ProjectID, SubjectKind: row.SubjectKind,
			SubjectKey: row.SubjectKey, CommentID: &cp, Reason: "abuso", ByName: "eva"}); err != nil {
			t.Fatal(err)
		}
	}, func() error {
		_, _, err := e.conv.PurgeBy(ctx, e.cp.ID, orig.ID, e.ana.ID, nil)
		return err
	}, conv.ErrKept)
}

// Eliminar un título de un issue trasladado bloquea las descripciones del original a la copia, como ocultar y como lockChain: a
// la vez que alguien que las toma en ese orden no hay abrazo mortal.
func TestPurgeTitleLocksTheOriginalFirst(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "uno", Body: "texto"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, i.Number, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetTitle(ctx, ocp, res.Issue.Number, ana, "dos"); err != nil {
		t.Fatal(err)
	}
	old, err := e.svc.OldTitles(ctx, ocp, res.Issue.Number)
	if err != nil || len(old) != 1 {
		t.Fatalf("títulos: %v %+v", err, old)
	}
	id := func(project uuid.UUID) (id uuid.UUID) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_comments WHERE project_id = $1 AND role = 'description'", project).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	original, copied := id(e.cp.ID), id(ocp.ID)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)
	if _, err := q.LockComment(ctx, original); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.PurgeTitle(ctx, ocp, res.Issue.Number, old[0].Event, old[0].Field, conv.Purger{UserID: e.ana.ID, Name: "ana"})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("no esperó: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if _, err := q.LockComment(ctx, copied); err != nil {
		t.Fatalf("la copia estaba tomada antes que el original: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("se quedó esperando")
	}
}

func second(t *testing.T, e env, handle string) conv.Purger {
	t.Helper()
	_, p := moderator(t, e, handle)
	return p
}

func purgeTitleByTwo(t *testing.T, e env, number int, old issues.OldTitle, first, confirm conv.Purger) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.svc.PurgeTitle(ctx, e.cp, number, old.Event, old.Field, first); !errors.Is(err, conv.ErrNeedsSecond) {
		t.Fatalf("pedir (%s): %v", first.Name, err)
	}
	got, err := e.svc.PurgeTitle(ctx, e.cp, number, old.Event, old.Field, confirm)
	if err != nil || got.AskedBy != first.Name {
		t.Fatalf("confirmar (%s): %v %+v", confirm.Name, err, got)
	}
}

// D111: el título de un issue ajeno pide dos personas, venga por el cambio que venga, y la descripción reportada lo retiene.
func TestForeignTitleNeedsASecondPerson(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	eva, leo := second(t, e, "eva"), second(t, e, "leo")
	i, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "zzclave", Body: "texto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"limpio", "zzclave", "final"} {
		if err := e.svc.SetTitle(ctx, e.cp, i.Number, ana, title); err != nil {
			t.Fatal(err)
		}
	}
	old := oldTitle(t, e, i.Number, "zzclave")
	var pending *conv.PurgePending
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, old.Event, old.Field, eva); !errors.As(err, &pending) || !pending.New {
		t.Fatalf("pedir: %v", err)
	}
	// Por otro cambio donde está el mismo título es la misma petición: quien la pidió no la confirma.
	var last int64
	if err := e.pool.QueryRow(ctx, "SELECT id FROM conv_events WHERE project_id = $1 AND kind = 'renamed' AND data->>'from' = 'zzclave' ORDER BY id DESC LIMIT 1",
		e.cp.ID).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, last, "from", eva); !errors.As(err, &pending) || pending.New {
		t.Fatalf("por otro cambio: %v %+v", err, pending)
	}
	reportComment(t, e, e.q, description(t, e, i.Number))
	if _, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, old.Event, old.Field, leo); !errors.Is(err, conv.ErrReported) {
		t.Fatalf("reportado: %v", err)
	}
	oldTitle(t, e, i.Number, "zzclave")
	if _, err := e.pool.Exec(ctx, "DELETE FROM reports"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.PurgeTitle(ctx, e.cp, i.Number, last, "from", leo); err != nil || got.AskedBy != "eva" {
		t.Fatalf("confirmar: %v %+v", err, got)
	}
}

// El título se va de las entregas del proyecto, también de las de un webhook de organización.
func TestPurgeTitleInOrgDeliveries(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	row := func(sql string, args ...any) (out string) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	// La entrega es de este proyecto por su project_id, lleve el nombre que lleve la carga.
	row(`INSERT INTO projects (org_id, slug, name, jigd_project) SELECT org_id, 'nombre-viejo', 'Otro', 'otro-nombre-viejo'
		FROM projects WHERE id = $1 RETURNING id::text`, e.cp.ID)
	hook := row(`INSERT INTO webhooks (org_id, name, url, format, events, secret_sealed, secret_hint)
		SELECT org_id, 'h', 'https://example.test/h', 'json', ARRAY['issue.opened'], '\x00', 'abcd' FROM projects WHERE id = $1 RETURNING id::text`, e.cp.ID)
	delivery := func(event, data string) string {
		return row(`INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, project_id)
			VALUES ($1::uuid, gen_random_uuid(), $2, jsonb_build_object('project', jsonb_build_object('slug', 'nombre-viejo'), 'data', $3::text::jsonb), $4)
			RETURNING id::text`, hook, event, data, e.cp.ID)
	}
	opened := delivery("issue.opened", `{"number":1,"title":"zzclave"}`)
	commented := delivery("comment.created", `{"subject":{"kind":"issue","key":"1","title":"zzclave"}}`)
	if err := e.q.ScrubIssueTitleDeliveries(ctx, store.ScrubIssueTitleDeliveriesParams{ProjectID: e.cp.ID, Number: "1", Title: "zzclave"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.ScrubSubjectTitleDeliveries(ctx, store.ScrubSubjectTitleDeliveriesParams{ProjectID: e.cp.ID, Number: "1", Title: "zzclave"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{opened, commented} {
		if got := row(`SELECT payload::text FROM webhook_deliveries WHERE id = $1::uuid`, id); strings.Contains(got, "zzclave") {
			t.Errorf("queda el título: %s", got)
		}
	}
}
