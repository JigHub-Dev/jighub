package conv_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

type env struct {
	pool *pgxpool.Pool
	svc  *conv.Service
	q    *store.Queries
	proj conv.Project
	ana  store.User
	beto store.User
}

func setup(t *testing.T) env {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "acuario", Name: "acuario", JigdProject: "acuario", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range []store.Project{p, other} {
		for tx := int64(1); tx <= 5; tx++ {
			if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{
				ProjectID: pr.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "robot", Motive: "motivo", Task: "t", Folder: "f",
				LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	beto, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	return env{pool: pool, svc: conv.New(pool, q), q: q, proj: conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}, ana: ana, beto: beto}
}

func readsAll(context.Context, uuid.UUID) bool { return true }

func TestCommentsMentionsRefs(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana, beto := conv.User(e.ana.ID, "ana"), conv.User(e.beto.ID, "beto")

	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Hola @beto y @robot, mira @4 y acuario@2, también @99 y <script>x</script>"})
	if err != nil {
		t.Fatal(err)
	}
	// aviso a beto, no a ana; el agente `robot` conoce el tronco
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
	if len(notes) != 1 || notes[0].Kind != "mention" || notes[0].FromName != "ana" {
		t.Fatalf("avisos de beto = %+v", notes)
	}
	agentNotes, _ := e.q.ListAgentNotices(ctx, store.ListAgentNoticesParams{ProjectID: e.proj.ID, RecipientAgent: ptr("robot"), Limit: 10})
	if len(agentNotes) != 1 {
		t.Fatalf("avisos del agente = %d", len(agentNotes))
	}
	// referencias: @4 y acuario@2 existen; @99 no
	back, _ := e.svc.Load(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "4"}, conv.Viewer{})
	if len(back.Entries) != 1 || back.Entries[0].Back == nil || !strings.HasSuffix(back.Entries[0].Back.Href, "/cambio/3") {
		t.Fatalf("referencia entrante de @4: %+v", back.Entries)
	}
	got, err := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Count != 1 || len(got.Entries) != 1 {
		t.Fatalf("conversación: %+v", got)
	}
	html := got.Entries[0].Thread.Root.HTML
	for _, want := range []string{`href="/equipo/jighub/cambio/4"`, `href="/equipo/acuario/cambio/2"`, `ref-mencion`, `href="/u/beto"`} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q en %s", want, html)
		}
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "/cambio/99") {
		t.Errorf("html inseguro o con enlace roto: %s", html)
	}
	if !got.Entries[0].Thread.Root.CanEdit {
		t.Error("ana debe poder editar lo suyo")
	}

	// respuesta de beto: avisa a ana
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "Gracias", ThreadID: &c.ID}); err != nil {
		t.Fatal(err)
	}
	notes, _ = e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.ana.ID, Limit: 10})
	if len(notes) != 1 || notes[0].Kind != "reply" {
		t.Fatalf("avisos de ana = %+v", notes)
	}
	// una respuesta a una respuesta o a otro sujeto se rechaza
	if _, err := e.svc.AddComment(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "5"}, beto, conv.CommentInput{Body: "x", ThreadID: &c.ID}); err != conv.ErrBadThread {
		t.Fatalf("hilo de otro sujeto: %v", err)
	}
	if _, err := e.svc.AddComment(ctx, sub, beto, conv.CommentInput{Body: "   "}); err != conv.ErrEmpty {
		t.Fatalf("vacío: %v", err)
	}
}

func TestEditDeleteHistoryReactions(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "2"}
	ana := conv.User(e.ana.ID, "ana")
	c, _ := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "uno"})
	if _, err := e.svc.EditComment(ctx, c.ID, ana, "dos con @beto"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.EditComment(ctx, c.ID, ana, "tres con @beto"); err != nil {
		t.Fatal(err)
	}
	notes, _ := e.q.ListNoticesForUser(ctx, store.ListNoticesForUserParams{RecipientUserID: &e.beto.ID, Limit: 10})
	if len(notes) != 1 {
		t.Fatalf("la mención repetida en una edición no debe avisar otra vez: %d", len(notes))
	}
	hist, _ := e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if len(hist) != 2 || hist[0].Raw != "uno" || hist[1].Raw != "dos con @beto" {
		t.Fatalf("historial = %+v", hist)
	}
	on, err := e.svc.ToggleReaction(ctx, c.ID, e.beto.ID, "cohete")
	if err != nil || !on {
		t.Fatalf("reaccionar: %v %v", on, err)
	}
	got, _ := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.beto.ID})
	r := got.Entries[0].Thread.Root.Reactions
	if len(r) != 1 || r[0].Count != 1 || !r[0].Mine || got.Entries[0].Thread.Root.EditedAt == nil {
		t.Fatalf("reacciones = %+v", r)
	}
	if got.Entries[0].Thread.Root.CanEdit {
		t.Error("beto no edita lo de ana")
	}
	if off, _ := e.svc.ToggleReaction(ctx, c.ID, e.beto.ID, "cohete"); off {
		t.Error("la segunda vez quita la reacción")
	}
	if _, err := e.svc.ToggleReaction(ctx, c.ID, e.beto.ID, "nope"); err != conv.ErrBadEmoji {
		t.Errorf("emoji inválido: %v", err)
	}
	if err := e.svc.DeleteComment(ctx, c.ID, ana); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.Load(ctx, sub, conv.Viewer{})
	if got.Count != 0 || len(got.Entries) != 0 {
		t.Fatalf("un comentario borrado sin respuestas no se muestra: %+v", got.Entries)
	}
	hist, _ = e.svc.History(ctx, c.ID, e.proj, conv.Viewer{Moderator: true})
	if len(hist) != 3 || hist[2].Action != "delete" {
		t.Fatalf("el borrado queda en el historial: %+v", hist)
	}
}

func TestDescriptionAndLineAnchor(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "1"}
	ana := conv.User(e.ana.ID, "ana")
	if err := e.svc.SetDescription(ctx, sub, ana, "# Qué hace\n\nRelacionado con @2."); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetDescription(ctx, sub, ana, "# Qué hace\n\nY además @3."); err != nil {
		t.Fatal(err)
	}
	got, _ := e.svc.Load(ctx, sub, conv.Viewer{})
	if !strings.Contains(got.Description.HTML, "<h2>") || got.Description.EditedAt == nil {
		t.Fatalf("descripción: %+v", got.Description)
	}
	back, _ := e.svc.Load(ctx, conv.Subject{Project: e.proj, Kind: "land", Key: "2"}, conv.Viewer{})
	for _, en := range back.Entries {
		if en.Back != nil {
			t.Error("la referencia reescrita de la descripción no debe seguir apuntando a @2")
		}
	}

	diff := "--- a/x.go\n+++ b/x.go\n@@ -10,4 +10,5 @@ func f()\n a\n-b\n+B\n+B2\n c\n"
	ctxLines, ok := conv.ContextFromDiff(diff, "new", 12, 3)
	if !ok || len(ctxLines) != 4 || !ctxLines[3].Sel || ctxLines[3].Text != "B2" || ctxLines[1].Op != "-" {
		t.Fatalf("contexto = %+v %v", ctxLines, ok)
	}
	if _, ok := conv.ContextFromDiff(diff, "old", 99, 3); ok {
		t.Fatal("línea inexistente")
	}
	c, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "¿y si es nil?", Anchor: &conv.Anchor{Tx: 1, Path: "x.go", Side: "new", Line: 12, Ctx: ctxLines}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddComment(ctx, sub, ana, conv.CommentInput{Body: "x", Anchor: &conv.Anchor{Path: "x.go", Side: "mid", Line: 1}}); err != conv.ErrBadAnchor {
		t.Fatalf("lado inválido: %v", err)
	}
	got, _ = e.svc.Load(ctx, sub, conv.Viewer{})
	if len(got.Lines) != 1 || got.Lines[0].Root.Anchor.Path != "x.go" || len(got.Lines[0].Root.Anchor.Ctx) != 4 || got.OpenLines != 1 {
		t.Fatalf("hilos por línea = %+v", got.Lines)
	}
	if err := e.svc.SetResolved(ctx, c.ID, true, ana); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.Load(ctx, sub, conv.Viewer{})
	if !got.Lines[0].Resolved || got.OpenLines != 0 {
		t.Fatalf("resuelto = %+v", got.Lines[0])
	}
}

func ptr[T any](v T) *T { return &v }

// Una referencia a otro proyecto solo se enlaza si quien mira puede leerlo, y `org/proyecto@N` es la forma explícita de la
// misma referencia; una organización ajena no se enlaza nunca.
func TestCrossProjectRefsRespectReadAccess(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.AddComment(all, sub, ana, conv.CommentInput{Body: "mira acuario@2, equipo/acuario@1 y otra/acuario@4"}); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Load(all, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	html := got.Entries[0].Thread.Root.HTML
	for _, want := range []string{`href="/equipo/acuario/cambio/2"`, `href="/equipo/acuario/cambio/1"`} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q en %s", want, html)
		}
	}
	if strings.Contains(html, "/cambio/4") {
		t.Errorf("otra organización no se enlaza: %s", html)
	}

	// Sin acceso al otro proyecto: texto plano.
	none := conv.WithReadable(context.Background(), func(context.Context, uuid.UUID) bool { return false })
	got, err = e.svc.Load(none, sub, conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	html = got.Entries[0].Thread.Root.HTML
	if strings.Contains(html, "/equipo/acuario/") || !strings.Contains(html, "acuario@2") {
		t.Errorf("sin lectura debe quedar texto plano: %s", html)
	}
	// Sin función de lectura tampoco se enlaza (lo seguro es no enlazar).
	got, _ = e.svc.Load(context.Background(), sub, conv.Viewer{})
	if strings.Contains(got.Entries[0].Thread.Root.HTML, "/equipo/acuario/") {
		t.Error("sin función de lectura no debe enlazar otro proyecto")
	}

	// La referencia entrante desde otro proyecto solo la ve quien lo lee.
	target := conv.Subject{Project: conv.Project{ID: e.other(t), OrgID: e.proj.OrgID, OrgSlug: "equipo", Slug: "acuario"}, Kind: "land", Key: "2"}
	if seen, _ := e.svc.Load(all, target, conv.Viewer{}); len(seen.Entries) != 1 || seen.Entries[0].Back == nil {
		t.Fatalf("la referencia entrante debe verse con lectura: %+v", seen.Entries)
	}
	if seen, _ := e.svc.Load(none, target, conv.Viewer{}); len(seen.Entries) != 0 {
		t.Fatalf("sin lectura del proyecto de origen no hay referencia entrante: %+v", seen.Entries)
	}
}

func (e env) other(t *testing.T) uuid.UUID {
	t.Helper()
	p, err := e.q.ProjectBySlug(context.Background(), store.ProjectBySlugParams{OrgID: e.proj.OrgID, Slug: "acuario"})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

// El evento «enlazó» no dice el destino a quien no puede leer ese otro proyecto.
func TestEventoDeEnlaceAOtroProyecto(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	sub := conv.Subject{Project: e.proj, Kind: "land", Key: "3"}
	if err := e.svc.AddLink(all, sub, conv.User(e.ana.ID, "ana"), "relates", "acuario@2"); err != nil {
		t.Fatal(err)
	}
	data := func(ctx context.Context) map[string]any {
		cv, err := e.svc.Load(ctx, sub, conv.Viewer{})
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range cv.Entries {
			if en.Event != nil && en.Event.Kind == "linked" {
				return en.Event.Data
			}
		}
		t.Fatal("falta el evento")
		return nil
	}
	if d := data(all); d["target"] != "acuario@2" || d["hidden"] != nil {
		t.Errorf("quien lee ve el destino: %v", d)
	}
	if d := data(context.Background()); d["target"] != nil || d["hidden"] != true {
		t.Errorf("quien no lee no lo ve: %v", d)
	}
}
