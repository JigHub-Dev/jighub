package issues_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

func (e env) create(t *testing.T, cp conv.Project, title string) int {
	t.Helper()
	i, err := e.svc.Create(context.Background(), cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return i.Number
}

func (e env) events(t *testing.T, cp conv.Project, n int) []conv.Event {
	t.Helper()
	cv, err := e.conv.Load(context.Background(), issues.Subject(cp, n), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	var out []conv.Event
	for _, en := range cv.Entries {
		if en.Event != nil {
			out = append(out, *en.Event)
		}
	}
	return out
}

func (e env) state(t *testing.T, cp conv.Project, n int, userID uuid.UUID) string {
	t.Helper()
	var state string
	err := e.pool.QueryRow(context.Background(),
		"SELECT coalesce((SELECT state FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2 AND user_id = $3), '')",
		cp.ID, strconv.Itoa(n), userID).Scan(&state)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestTransferCarriesReactionsSubscriptionsAndLock(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	mute, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "mar", DisplayName: "Mar"})
	if err != nil {
		t.Fatal(err)
	}
	blind, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.CanUserRead = func(_ context.Context, userID, _ uuid.UUID) bool { return userID != blind.ID && userID != mute.ID }
	n := e.create(t, e.cp, "Con gente detrás")
	root, err := e.conv.AddComment(ctx, issues.Subject(e.cp, n), ana, conv.CommentInput{Body: "Aquí"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO conv_reactions (comment_id, user_id, emoji) VALUES ($1, $2, '+1')", root.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	for user, state := range map[uuid.UUID]string{e.ana.ID: "subscribed", mute.ID: "muted", blind.ID: "subscribed"} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason) VALUES ($1, 'issue', $2, $3, $4, 'manual')
			ON CONFLICT (project_id, subject_kind, subject_key, user_id) DO UPDATE SET state = excluded.state`, e.cp.ID, strconv.Itoa(n), user, state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, "UPDATE issues SET locked = true, lock_reason = 'ruido' WHERE project_id = $1 AND number = $2", e.cp.ID, n); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, n, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	var reactions int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM conv_reactions r JOIN conv_comments c ON c.id = r.comment_id WHERE c.project_id = $1", ocp.ID).Scan(&reactions); err != nil || reactions != 1 {
		t.Fatalf("reacciones en el destino: %d %v", reactions, err)
	}
	if got := e.state(t, ocp, res.Issue.Number, e.ana.ID); got != "subscribed" {
		t.Fatalf("suscripción: %q", got)
	}
	if got := e.state(t, ocp, res.Issue.Number, mute.ID); got != "muted" {
		t.Fatalf("un silencio viaja aunque no lea el destino: %q", got)
	}
	if got := e.state(t, ocp, res.Issue.Number, blind.ID); got != "" {
		t.Fatalf("quien no lee el destino no queda suscrito: %q", got)
	}
	if got := e.state(t, e.cp, n, e.ana.ID); got != "" {
		t.Fatalf("la suscripción se muda, no se duplica: %q", got)
	}
	moved, err := e.svc.Get(ctx, ocp, res.Issue.Number)
	if err != nil || !moved.Locked || moved.LockReason != "ruido" {
		t.Fatalf("el bloqueo de la conversación viaja: %+v %v", moved, err)
	}
}

// Transferir un árbol de uno en uno: cada paso suelta lo que queda en el origen y rehace lo que ya está en el destino.
func TestTransferReleasesAndRebuildsRelations(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	parent, child, blocker := e.create(t, e.cp, "Padre"), e.create(t, e.cp, "Hijo"), e.create(t, e.cp, "Bloqueador")
	if err := e.svc.SetParent(ctx, e.cp, child, ana, parent); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddBlocker(ctx, e.cp, parent, ana, blocker); err != nil {
		t.Fatal(err)
	}

	first, err := e.svc.Transfer(ctx, e.cp, parent, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Released) != 2 {
		t.Fatalf("sueltas: %+v", first.Released)
	}
	if rel, _ := e.svc.Relations(ctx, e.cp, child); rel.Parent != nil {
		t.Fatalf("el hijo quedó colgando del original: %+v", rel.Parent)
	}
	var noted bool
	for _, ev := range e.events(t, e.cp, child) {
		noted = noted || ev.Kind == "sub_removed" && ev.Data["transfer"] == true
	}
	if !noted {
		t.Fatal("el hijo debe contar que se soltó")
	}

	second, err := e.svc.Transfer(ctx, e.cp, child, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Released) != 0 {
		t.Fatalf("no tenía relaciones ya: %+v", second.Released)
	}
	rel, err := e.svc.Relations(ctx, ocp, second.Issue.Number)
	if err != nil || rel.Parent == nil || rel.Parent.Number != first.Issue.Number {
		t.Fatalf("el padre no se rehízo: %+v %v", rel, err)
	}
	third, err := e.svc.Transfer(ctx, e.cp, blocker, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	rel, err = e.svc.Relations(ctx, ocp, first.Issue.Number)
	if err != nil || len(rel.BlockedBy) != 1 || rel.BlockedBy[0].Number != third.Issue.Number {
		t.Fatalf("el bloqueo no se rehízo: %+v %v", rel, err)
	}

	// Lo soltado nombra números del origen: quien no lo lee no los ve.
	cv, _ := e.conv.Load(ctx, issues.Subject(ocp, first.Issue.Number), conv.Viewer{})
	blind := conv.WithReadable(context.Background(), readsNone)
	e.svc.Redact(blind, ocp, cv.Entries)
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "transferred_in" && (en.Event.Data["released"] != nil || en.Event.Data["project"] != nil) {
			t.Fatalf("sin redactar: %+v", en.Event.Data)
		}
	}
}

// El issue ya cerrado por un land sigue ligado a él: revertirlo lo reabre en el destino.
func TestTransferredClosedIssueReopensOnRevert(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	n := e.create(t, e.cp, "Arreglado y mudado")
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 0})
	e.land(t, 1, "land", "fixes #1", "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, n, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Issue.ClosedByLand(e.proj.ID, 1) {
		t.Fatalf("el nuevo no recuerda el land: %+v", res.Issue)
	}
	of := int64(1)
	e.land(t, 2, "revert", "revierte @1", "", &of)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 2}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, res.Issue.Number); !i.Open() {
		t.Fatal("el nuevo sigue cerrado tras la reversión")
	}
}

// Un land cuyo autor no puede entrar cambios en el destino no cierra allí: queda como referencia.
func TestCrossCloseNeedsPermissionInTarget(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	other, ocp := e.second(t)
	e.svc.MayCloseFrom = func(context.Context, store.User, uuid.UUID) (bool, error) { return false, nil }
	e.create(t, ocp, "Ajeno")
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 0})
	e.land(t, 1, "land", "fixes otro#1 "+e.confirmado(t, 1, issues.Confirmado{Project: other.ID, Number: 1}), "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, 1); !i.Open() {
		t.Fatal("se cerró sin permiso")
	}
	lands, _ := e.svc.Lands(ctx, ocp, 1)
	if len(lands) != 1 || lands[0].Rel != "refs" {
		t.Fatalf("lands: %+v", lands)
	}
}

// Un `fixes` pendiente sigue al issue transferido, pero el permiso se mira en el proyecto a donde fue.
func TestFixesDoesNotFollowTransferWithoutPermission(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	e.svc.MayCloseFrom = func(_ context.Context, _ store.User, target uuid.UUID) (bool, error) { return target == e.proj.ID, nil }
	n := e.create(t, e.cp, "Se muda antes de cerrarse")
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 0})
	e.land(t, 1, "land", "fixes #1", "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, n, ocp, conv.User(e.ana.ID, "ana"))
	if err != nil {
		t.Fatal(err)
	}
	green := uint64(1)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Green: &green, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, res.Issue.Number); !i.Open() {
		t.Fatal("se cerró sin permiso en el destino")
	}
}

// Un `fixes` que espera @verde se muda con el issue, pero en el otro proyecto queda como cita: no consta que quien lo entró
// pudiera cerrar allí con ese acceso. Una persona lo cierra por ese cambio, y revertirlo lo reabre.
func TestPendingFixMovesWithTransferredIssue(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	n := e.create(t, e.cp, "Se muda esperando @verde")
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 0})
	e.land(t, 1, "land", "fixes #1", "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, n, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	lands, err := e.svc.Lands(ctx, ocp, res.Issue.Number)
	if err != nil || len(lands) != 1 || lands[0].Rel != "refs" || lands[0].NotClosed != issues.SinPermiso {
		t.Fatalf("en el nuevo: %+v %v", lands, err)
	}
	if old, err := e.svc.Lands(ctx, e.cp, n); err != nil || len(old) != 1 || old[0].Rel != "refs" {
		t.Fatalf("en el original: %+v %v", old, err)
	}
	green := uint64(1)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Green: &green, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, res.Issue.Number); !i.Open() {
		t.Fatal("se cerró solo en otro proyecto")
	}
	if err := e.svc.CloseForChange(ctx, ocp, res.Issue.Number, ana, e.proj.ID, 1); err != nil {
		t.Fatal(err)
	}
	one := int64(1)
	e.land(t, 2, "revert", "revierte @1", "", &one)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 2}); err != nil {
		t.Fatal(err)
	}
	if i, err := e.svc.Get(ctx, ocp, res.Issue.Number); err != nil || !i.Open() {
		t.Fatalf("revertir reabre el nuevo: %+v %v", i, err)
	}
}

// Un land que se lee después del traslado y nombra el número viejo se enlaza con el issue nuevo.
func TestFixReadAfterTransferLinksToNewIssue(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	n := e.create(t, e.cp, "Se muda antes del land")
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 0})
	res, err := e.svc.Transfer(ctx, e.cp, n, ocp, conv.User(e.ana.ID, "ana"))
	if err != nil {
		t.Fatal(err)
	}
	e.land(t, 1, "land", "fixes #1", "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if lands, err := e.svc.Lands(ctx, ocp, res.Issue.Number); err != nil || len(lands) != 1 || lands[0].Tx != 1 {
		t.Fatalf("en el nuevo: %+v %v", lands, err)
	}
}

// El aviso de cierre no nombra el proyecto del land a quien no lo lee, ni llega a quien ya no lee el issue.
func TestCloseNoticeHidesForeignProject(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	other, ocp := e.second(t)
	outsider, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.CanUserRead = func(_ context.Context, userID, projectID uuid.UUID) bool {
		return userID != gone.ID && !(userID == outsider.ID && projectID == e.proj.ID)
	}
	n := e.create(t, ocp, "Con aviso")
	for _, user := range []uuid.UUID{outsider.ID, gone.ID} {
		if _, err := e.pool.Exec(ctx, "INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason) VALUES ($1, 'issue', $2, $3, 'subscribed', 'manual')", ocp.ID, strconv.Itoa(n), user); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 0})
	e.land(t, 1, "land", "fixes otro#1 "+e.confirmado(t, 1, issues.Confirmado{Project: other.ID, Number: n}), "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	text := func(userID uuid.UUID) string {
		var s string
		if err := e.pool.QueryRow(ctx, "SELECT coalesce(string_agg(excerpt, ' '), '') FROM conv_notices WHERE project_id = $1 AND kind = 'closed' AND recipient_user_id = $2", ocp.ID, userID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := text(outsider.ID); !strings.Contains(got, "un cambio de otro proyecto") || strings.Contains(got, "jighub@") {
		t.Fatalf("aviso a quien no lee jighub: %q", got)
	}
	if got := text(gone.ID); got != "" {
		t.Fatalf("aviso a quien ya no lee el issue: %q", got)
	}
}

// Volver a importar no resucita el original de un issue que ya se transfirió.
func TestReimportLeavesTransferredIssueAlone(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	at := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	in := issues.ImportInput{Source: "github.com/acme/app", SourceNumber: 1, SourceUpdated: at, Title: "Del origen", Author: "github:octo", Open: true, CreatedAt: at, By: "ana"}
	first, err := e.svc.Import(ctx, e.cp, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Transfer(ctx, e.cp, first.Number, ocp, conv.User(e.ana.ID, "ana")); err != nil {
		t.Fatal(err)
	}
	if st, err := e.svc.ImportStateOf(ctx, e.cp, in.Source, 1); err != nil || !st.Moved {
		t.Fatalf("estado: %+v %v", st, err)
	}
	in.SourceUpdated = at.Add(time.Hour)
	again, err := e.svc.Import(ctx, e.cp, in)
	if err != nil || again.Changed || again.Number != first.Number {
		t.Fatalf("reimportar: %+v %v", again, err)
	}
	if i, _ := e.svc.Get(ctx, e.cp, first.Number); i.Open() {
		t.Fatal("el original se reabrió")
	}
}

// Las tarjetas de tablero siguen al issue: misma posición, ahora con el número y el proyecto nuevos.
func TestTransferMovesBoardCards(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	n := e.create(t, e.cp, "En el tablero")
	board, err := e.q.InsertBoard(ctx, store.InsertBoardParams{OrgID: e.cp.OrgID, Number: 1, Title: "Plan", Visibility: "internal", CreatedByName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	num := int32(n)
	card, err := e.q.InsertBoardIssueItem(ctx, store.InsertBoardIssueItemParams{BoardID: board.ID, ProjectID: &e.cp.ID, IssueNumber: &num, Position: 2048, AddedBy: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, n, ocp, conv.User(e.ana.ID, "ana"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: board.ID, ID: card.ID})
	if err != nil || got.ProjectID == nil || *got.ProjectID != ocp.ID || got.IssueNumber == nil || int(*got.IssueNumber) != res.Issue.Number || got.Position != 2048 {
		t.Fatalf("tarjeta = %+v %v", got, err)
	}
}
