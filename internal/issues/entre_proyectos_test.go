package issues_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// second crea el proyecto `otro` de la misma organización.
func (e env) second(t *testing.T) (store.Project, conv.Project) {
	t.Helper()
	p, err := e.q.EnsureProject(context.Background(), store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	return p, conv.Project{ID: p.ID, OrgID: e.cp.OrgID, OrgSlug: "equipo", Slug: "otro"}
}

func (e env) landIn(t *testing.T, projectID uuid.UUID, tx int64, kind, motive string, of *int64) {
	t.Helper()
	if err := e.q.UpsertTrunkRecord(context.Background(), store.UpsertTrunkRecordParams{
		ProjectID: projectID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of, Agent: "robot", Motive: motive, Task: "", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
}

func readsAll(context.Context, uuid.UUID) bool  { return true }
func readsNone(context.Context, uuid.UUID) bool { return false }

// confirmado apunta, como al unir, que la cuenta de robot entra el @tx con esos cierres ya comprobados, y devuelve la marca que
// va en su motivo. Es la única forma de cerrar en otro proyecto.
func (e env) confirmado(t *testing.T, tx uint64, closes ...issues.Confirmado) string {
	t.Helper()
	m, ok := e.svc.Jig.(*motorFijo)
	if !ok {
		m = &motorFijo{shows: map[uint64]jigd.Show{}}
		e.svc.Jig = m
	}
	m.shows[tx] = jigd.Show{Record: jigd.Record{Agent: "robot"}}
	mark, err := issues.Marcar(context.Background(), e.q, e.proj.ID, e.bot.ID, 1, closes, issues.Entra{Agent: "robot"})
	if err != nil {
		t.Fatal(err)
	}
	return mark
}

// Un token limitado a un proyecto no cierra en otro. De un motivo suelto no se sabe con qué acceso entró, aunque la cuenta (aquí
// un agente) pueda en los dos: `Cierra otro#1` deja la cita. En otro proyecto solo cierra lo confirmado al unir.
func TestForeignIssueNeedsConfirmedAccess(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	other, ocp := e.second(t)
	e.svc.MayCloseFrom = func(context.Context, store.User, uuid.UUID) (bool, error) { return true, nil }
	loose := e.create(t, ocp, "Nombrado en un motivo suelto")
	asked := e.create(t, ocp, "Confirmado al unir")
	own := e.create(t, e.cp, "Propio")
	open := func(p conv.Project, n int) bool {
		t.Helper()
		i, err := e.svc.Get(ctx, p, n)
		if err != nil {
			t.Fatal(err)
		}
		return i.Open()
	}
	sync := func(tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	sync(0)
	e.land(t, 1, "land", "Cierra otro#1 y cierra jighub#1", "", nil)
	sync(1)
	if !open(ocp, loose) || open(e.cp, own) {
		t.Fatalf("motivo suelto: otro abierto=%v, propio abierto=%v", open(ocp, loose), open(e.cp, own))
	}
	if lands, err := e.svc.Lands(ctx, ocp, loose); err != nil || len(lands) != 1 || lands[0].Rel != "refs" || lands[0].NotClosed != issues.SinPermiso {
		t.Fatalf("queda la cita: %+v %v", lands, err)
	}
	e.land(t, 2, "land", "Unir "+e.confirmado(t, 2, issues.Confirmado{Project: other.ID, Number: asked}), "", nil)
	sync(2)
	if open(ocp, asked) || !open(ocp, loose) {
		t.Fatalf("confirmado: pedido abierto=%v, suelto abierto=%v", open(ocp, asked), open(ocp, loose))
	}
}

// `fixes otro#1` confirmado al unir cierra el #1 de otro cuando el land entra en @verde de jighub, y lo reabre si se revierte.
func TestCrossProjectFixesCloseAndReopen(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	other, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.Create(ctx, ocp, ana, issues.CreateInput{Title: "Falla en otro"}); err != nil {
		t.Fatal(err)
	}
	// jighub no tiene issues propios: el primer Reconcile solo marca desde dónde se lee.
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 0}); err != nil {
		t.Fatal(err)
	}
	e.land(t, 1, "land", "arregla la causa; fixes otro#1 "+e.confirmado(t, 1, issues.Confirmado{Project: other.ID, Number: 1}), "", nil)
	e.land(t, 2, "land", "menciona equipo/otro#1 sin cerrar y ajena/otro#1 que no cuenta", "", nil)
	green := func(n uint64, tip uint64) {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Green: &n, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	green(0, 2)
	if i, _ := e.svc.Get(ctx, ocp, 1); !i.Open() {
		t.Fatal("se cerró antes de @verde")
	}
	green(1, 2)
	i, err := e.svc.Load(ctx, ocp, 1)
	if err != nil {
		t.Fatal(err)
	}
	if i.Open() || i.CloseReason != issues.Resolved || i.ClosedByTx != 1 || i.ClosedByProjectID != e.proj.ID || i.ClosedByProject != "jighub" {
		t.Fatalf("otro#1 = %+v", i)
	}
	if !i.ClosedByLand(e.proj.ID, 1) || i.ClosedByLand(other.ID, 1) {
		t.Fatal("ClosedByLand debe distinguir el proyecto del land")
	}
	lands, _ := e.svc.Lands(ctx, ocp, 1)
	if len(lands) != 2 || lands[0].Project != "jighub" || lands[0].Hidden {
		t.Fatalf("lands de otro#1 = %+v", lands)
	}
	var fixed *issues.LandLink
	for k := range lands {
		if lands[k].Tx == 1 {
			fixed = &lands[k]
		}
	}
	if fixed == nil || fixed.Rel != "fixes" || fixed.State != "closed" || !strings.Contains(fixed.Motive, "fixes otro#1") {
		t.Fatalf("land que arregla: %+v", lands)
	}
	// El evento de cierre dice de qué proyecto vino el land.
	cv, _ := e.conv.Load(ctx, issues.Subject(ocp, 1), conv.Viewer{})
	var closed *conv.Event
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "closed" {
			closed = en.Event
		}
	}
	if closed == nil || closed.Data["project"] != "jighub" || closed.Actor.Kind != "system" {
		t.Fatalf("evento de cierre: %+v", closed)
	}
	// Quien no lee jighub no ve de qué land se trata.
	blind := conv.WithReadable(context.Background(), readsNone)
	hid, _ := e.svc.Load(blind, ocp, 1)
	if !hid.ClosedByHidden || hid.ClosedByProject != "" {
		t.Fatalf("cierre oculto: %+v", hid)
	}
	hl, _ := e.svc.Lands(blind, ocp, 1)
	if len(hl) != 1 { // la referencia suelta de un proyecto que no lee ni sale
		t.Fatalf("lands a ciegas: %+v", hl)
	}
	for _, l := range hl {
		if !l.Hidden || l.Project != "" || l.Motive != "" || l.Agent != "" {
			t.Fatalf("land que no debería verse: %+v", l)
		}
	}
	cv2, _ := e.conv.Load(blind, issues.Subject(ocp, 1), conv.Viewer{})
	e.svc.Redact(blind, ocp, cv2.Entries)
	for _, en := range cv2.Entries {
		if en.Event != nil && en.Event.Kind == "closed" && (en.Event.Data["hidden"] != true || en.Event.Data["project"] != nil || en.Event.Data["tx"] != nil) {
			t.Fatalf("evento sin redactar: %+v", en.Event.Data)
		}
	}
	// Desde el land se ve a qué issues apunta; sin leer `otro` no se nombra.
	li, _ := e.svc.IssuesOfLand(ctx, e.cp, 1)
	if len(li) != 1 || li[0].Project != "otro" || li[0].Number != 1 || li[0].State != "closed" {
		t.Fatalf("issues del land: %+v", li)
	}
	if li, _ := e.svc.IssuesOfLand(blind, e.cp, 1); len(li) != 0 {
		t.Fatalf("no debe nombrar un issue que no se puede leer: %+v", li)
	}

	// El servidor revierte el @1 de jighub: otro#1 se reabre con el evento.
	of := int64(1)
	e.land(t, 3, "revert", "revierte @1", "", &of)
	green(1, 3)
	if i, _ := e.svc.Get(ctx, ocp, 1); !i.Open() {
		t.Fatal("otro#1 sigue cerrado tras la reversión")
	}
	cv, _ = e.conv.Load(ctx, issues.Subject(ocp, 1), conv.Viewer{})
	var reopened *conv.Event
	for _, en := range cv.Entries {
		if en.Event != nil && en.Event.Kind == "reopened" {
			reopened = en.Event
		}
	}
	if reopened == nil || reopened.Data["project"] != "jighub" || reopened.Data["revert"] == nil {
		t.Fatalf("evento de reapertura: %+v", reopened)
	}
}

// El @5 de otro proyecto no reabre un issue que cerró el @5 de este: el cierre guarda de qué proyecto era el land.
func TestSameTxInAnotherProjectDoesNotReopen(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	other, ocp := e.second(t)
	ana := conv.User(e.ana.ID, "ana")
	_, _ = e.svc.Create(ctx, ocp, ana, issues.CreateInput{Title: "Uno de otro"})
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 0})
	e.land(t, 1, "land", "fixes otro#1 "+e.confirmado(t, 1, issues.Confirmado{Project: other.ID, Number: 1}), "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, 1); i.Open() {
		t.Fatal("sin verificador el land cuenta al entrar")
	}
	// `otro` revierte su propio @1, que no tiene nada que ver: el issue sigue cerrado.
	of := int64(1)
	e.landIn(t, other.ID, 1, "land", "otra cosa", nil)
	e.landIn(t, other.ID, 2, "revert", "revierte @1", &of)
	if err := e.svc.Reconcile(ctx, other, ocp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 2}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, 1); i.Open() {
		t.Fatal("el @1 de otro no cerró este issue: no puede reabrirlo")
	}
}

func TestTransferMovesTheIssue(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	other, ocp := e.second(t)
	ana, bot := conv.User(e.ana.ID, "ana"), conv.User(e.bot.ID, "robot")
	if _, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Uno cualquiera"}); err != nil {
		t.Fatal(err)
	}
	lb := e.svc.Labels()
	bug, err := lb.Create(ctx, e.cp, false, labels.Input{Name: "bug", Color: "dc2626"})
	if err != nil {
		t.Fatal(err)
	}
	solo, err := lb.Create(ctx, e.cp, false, labels.Input{Name: "solo-aqui", Color: "2563eb"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lb.Create(ctx, ocp, false, labels.Input{Name: "BUG", Color: "dc2626"}); err != nil {
		t.Fatal(err)
	}
	src, err := e.svc.Create(ctx, e.cp, ana, issues.CreateInput{Title: "Se guarda mal", Body: "Mira #1 y @robot.", LabelIDs: []uuid.UUID{bug.ID, solo.ID}, Assignees: []string{"robot"}})
	if err != nil {
		t.Fatal(err)
	}
	sub := issues.Subject(e.cp, src.Number)
	root, err := e.conv.AddComment(ctx, sub, ana, conv.CommentInput{Body: "Pasa con #1 también"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.conv.AddComment(ctx, sub, bot, conv.CommentInput{Body: "Lo miro", ThreadID: &root.ID}); err != nil {
		t.Fatal(err)
	}
	gone, _ := e.conv.AddComment(ctx, sub, ana, conv.CommentInput{Body: "borrado"})
	if err := e.conv.DeleteComment(ctx, gone.ID, ana); err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.Transfer(ctx, e.cp, src.Number, e.cp, ana); err != issues.ErrTransferSame {
		t.Fatalf("mismo proyecto: %v", err)
	}
	res, err := e.svc.Transfer(ctx, e.cp, src.Number, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if res.Issue.Number != 1 || res.Comments != 2 || len(res.LostLabels) != 1 || res.LostLabels[0] != "solo-aqui" {
		t.Fatalf("resultado = %+v", res)
	}
	moved, err := e.svc.Load(ctx, ocp, res.Issue.Number)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Title != "Se guarda mal" || !moved.Open() || moved.Author.Name != "ana" || len(moved.Labels) != 1 || len(moved.Assignees) != 1 || moved.Assignees[0].Name != "robot" {
		t.Fatalf("nuevo = %+v", moved)
	}
	cv, err := e.conv.Load(ctx, issues.Subject(ocp, 1), conv.Viewer{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cv.Description.Raw, "jighub#1") || cv.Description.Author.Name != "ana" {
		t.Fatalf("descripción: %+v", cv.Description)
	}
	var threads int
	var kinds []string
	for _, en := range cv.Entries {
		switch {
		case en.Thread != nil:
			threads++
			if en.Thread.Root.Author.Name != "ana" || !strings.Contains(en.Thread.Root.Raw, "jighub#1") || len(en.Thread.Replies) != 1 || en.Thread.Replies[0].Author.Name != "robot" {
				t.Fatalf("hilo copiado: %+v", en.Thread)
			}
			if en.Thread.Root.CreatedAt.After(time.Now().Add(-time.Nanosecond)) || en.Thread.Root.CreatedAt.IsZero() {
				t.Fatalf("la fecha del comentario debe ser la original: %v", en.Thread.Root.CreatedAt)
			}
		case en.Event != nil:
			kinds = append(kinds, en.Event.Kind)
			if en.Event.Kind == "transferred_in" && (en.Event.Data["project"] != "jighub" || en.Event.Data["n"] == nil) {
				t.Fatalf("evento: %+v", en.Event.Data)
			}
		}
	}
	if threads != 1 || len(kinds) != 1 || kinds[0] != "transferred_in" {
		t.Fatalf("threads=%d eventos=%v", threads, kinds)
	}

	// El origen queda cerrado como «no se hará», con su evento, y la redirección apunta al nuevo.
	old, _ := e.svc.Get(ctx, e.cp, src.Number)
	if old.Open() || old.CloseReason != issues.NotPlanned {
		t.Fatalf("origen = %+v", old)
	}
	mv, ok, err := e.svc.MovedTo(ctx, e.proj.ID, src.Number)
	if err != nil || !ok || mv.ToProjectID != other.ID || mv.ToNumber != 1 || mv.ToProject != "otro" {
		t.Fatalf("MovedTo = %+v %v %v", mv, ok, err)
	}
	if _, ok, _ := e.svc.MovedTo(ctx, e.proj.ID, 1); ok {
		t.Fatal("el #1 no se transfirió")
	}
	info, _ := e.svc.TransferInfoOf(ctx, ocp, 1)
	if info.From == nil || info.From.Project != "jighub" || info.From.Number != src.Number || info.To != nil {
		t.Fatalf("info del destino: %+v", info)
	}
	blind := conv.WithReadable(context.Background(), readsNone)
	if info, _ := e.svc.TransferInfoOf(blind, ocp, 1); info.From == nil || !info.From.Hidden || info.From.Project != "" {
		t.Fatalf("info oculta: %+v", info)
	}
	if _, err := e.svc.Transfer(ctx, e.cp, src.Number, ocp, ana); err != issues.ErrTransferred {
		t.Fatalf("segunda transferencia: %v", err)
	}

	// Un `fixes #2` sigue al issue transferido, pero sin acceso confirmado al proyecto nuevo queda en cita.
	_ = e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 0})
	e.land(t, 1, "land", "arregla el guardado, fixes #2", "", nil)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, 1); !i.Open() {
		t.Fatal("un land sin acceso confirmado no debe cerrar en el proyecto adonde se transfirió")
	}
}

// Un agente de jig sin cuenta no cierra fuera de su proyecto: queda una referencia que solo ve quien lee el de origen.
func TestAgentWithoutAccountOnlyReferencesOtherProject(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	_, ocp := e.second(t)
	if _, err := e.svc.Create(ctx, ocp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Ajeno"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Tip: 0}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{
		ProjectID: e.proj.ID, Tx: 1, Kind: "land", Agent: "fantasma", Motive: "fixes otro#1", Task: "t", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	green := uint64(1)
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Green: &green, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if i, _ := e.svc.Get(ctx, ocp, 1); !i.Open() {
		t.Fatal("un agente sin cuenta cerró un issue de otro proyecto")
	}
	// Pasado el plazo para saber de quién es, queda en mención.
	e.svc.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasSolas, Green: &green, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	if lands, _ := e.svc.Lands(ctx, ocp, 1); len(lands) != 1 || lands[0].Rel != "refs" {
		t.Fatalf("quien lee el origen ve la referencia: %+v", lands)
	}
	if lands, _ := e.svc.Lands(conv.WithReadable(context.Background(), readsNone), ocp, 1); len(lands) != 0 {
		t.Fatalf("quien no lee el origen no ve nada: %+v", lands)
	}
}
