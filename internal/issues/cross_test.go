package issues_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// third crea el proyecto `mas` de la misma organización.
func (e env) third(t *testing.T) (store.Project, conv.Project) {
	t.Helper()
	p, err := e.q.EnsureProject(context.Background(), store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "mas", Name: "mas", JigdProject: "mas", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	return p, conv.Project{ID: p.ID, OrgID: e.cp.OrgID, OrgSlug: "equipo", Slug: "mas"}
}

func crossNames(t *testing.T, e env, ctx context.Context, p conv.Project, n int) []string {
	t.Helper()
	l, err := e.svc.Cross(ctx, p, n)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range l {
		out = append(out, r.Rel+" "+r.Project)
	}
	return out
}

// Lo que va a un proyecto que quien mira no lee no existe para él: ni en la lista, ni en la cuenta, ni en la línea de tiempo, ni
// en el error que recibe.
func TestCrossDependenciesOnlyWhatYouCanRead(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	_, ocp := e.second(t)
	mine := e.create(t, e.cp, "Propio")
	theirs := e.create(t, ocp, "Secreto del otro proyecto")
	before := eventKinds(t, e, mine)
	was, err := e.svc.Get(all, e.cp, mine)
	if err != nil {
		t.Fatal(err)
	}

	if err := e.svc.Relate(none, e.cp, mine, ana, issues.RelBlockedBy, ocp, theirs); !errors.Is(err, issues.ErrCrossRelation) {
		t.Fatalf("sin leer el otro: %v", err)
	}
	if err := e.svc.Relate(none, e.cp, mine, ana, issues.RelBlockedBy, ocp, 99); !errors.Is(err, issues.ErrCrossRelation) {
		t.Fatalf("sin leer el otro, uno que no existe: %v", err)
	}
	if err := e.svc.Relate(all, e.cp, mine, ana, issues.RelBlockedBy, ocp, 99); !errors.Is(err, issues.ErrCrossRelation) {
		t.Fatalf("inexistente: %v", err)
	}
	if err := e.svc.Relate(all, e.cp, mine, ana, issues.RelBlockedBy, e.cp, mine); !errors.Is(err, issues.ErrCrossSame) {
		t.Fatalf("mismo proyecto: %v", err)
	}
	for range 2 { // repetir no hace nada
		if err := e.svc.Relate(all, e.cp, mine, ana, issues.RelBlockedBy, ocp, theirs); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.Cross(all, e.cp, mine)
	if err != nil || len(got) != 1 || got[0].Project != "otro" || got[0].Rel != issues.RelBlockedBy || got.OpenBlockers() != 1 {
		t.Fatalf("quien lee los dos: %+v %v", got, err)
	}
	// desde el otro lado, la misma al revés
	if got := crossNames(t, e, all, ocp, theirs); len(got) != 1 || got[0] != "blocks jighub" {
		t.Fatalf("del otro lado: %v", got)
	}
	if got := crossNames(t, e, none, e.cp, mine); len(got) != 0 {
		t.Fatalf("sin leer el otro: %v", got)
	}
	// ni las relaciones de siempre ni la línea de tiempo se enteran
	rel, err := e.svc.Relations(all, e.cp, mine)
	if err != nil || len(rel.BlockedBy) != 0 {
		t.Fatalf("relaciones del proyecto: %+v %v", rel, err)
	}
	if after := eventKinds(t, e, mine); len(after) != len(before) {
		t.Fatalf("no debe quedar evento: %v", after)
	}
	i, err := e.svc.Get(all, e.cp, mine)
	if err != nil || i.OpenBlockers != 0 || !i.UpdatedAt.Equal(was.UpdatedAt) {
		t.Fatalf("el issue no cambia: %+v %v", i, err)
	}
	// quien no lee el otro no puede quitarla
	if err := e.svc.Unrelate(none, e.cp, mine, conv.User(e.ana.ID, "ana"), issues.RelBlockedBy, ocp, theirs); !errors.Is(err, issues.ErrCrossRelation) {
		t.Fatalf("quitar sin leer: %v", err)
	}
	if err := e.svc.Unrelate(all, e.cp, mine, conv.User(e.ana.ID, "ana"), issues.RelBlockedBy, ocp, theirs); err != nil {
		t.Fatal(err)
	}
	if got := crossNames(t, e, all, e.cp, mine); len(got) != 0 {
		t.Fatalf("quitada: %v", got)
	}
}

// Sin ciclos entre lo que se ve, tampoco mezclando dependencias del proyecto y de fuera. Uno que pasa por un proyecto que no se
// lee no se delata.
func TestCrossDependencyCycles(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	other, ocp := e.second(t)
	a, b := e.create(t, e.cp, "A"), e.create(t, e.cp, "B")
	x := e.create(t, ocp, "X")
	// A bloquea a X, X bloquea a B
	if err := e.svc.Relate(all, e.cp, a, ana, issues.RelBlocks, ocp, x); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, e.cp, b, ana, issues.RelBlockedBy, ocp, x); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, e.cp, a, ana, issues.RelBlockedBy, ocp, x); !errors.Is(err, issues.ErrBlockCycle) {
		t.Fatalf("ciclo directo: %v", err)
	}
	// B bloquea a A cerraría A → X → B → A con una dependencia del proyecto
	if err := e.svc.AddBlocker(all, e.cp, a, ana, b); !errors.Is(err, issues.ErrBlockCycle) {
		t.Fatalf("ciclo mezclado: %v", err)
	}
	blind := conv.WithReadable(context.Background(), func(_ context.Context, id uuid.UUID) bool { return id != other.ID })
	if err := e.svc.AddBlocker(blind, e.cp, a, ana, b); err != nil {
		t.Fatalf("a quien no lee el otro no se le dice que hay ciclo: %v", err)
	}
}

// Transferir se lleva las relaciones de fuera; las que eran con el destino pasan a ser dependencias normales.
func TestTransferCarriesCrossDependencies(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	_, ocp := e.second(t)
	_, mcp := e.third(t)
	moving := e.create(t, e.cp, "Se muda")
	atDest := e.create(t, ocp, "Ya en el destino")
	aside := e.create(t, mcp, "En un tercero")
	if err := e.svc.Relate(all, e.cp, moving, ana, issues.RelBlockedBy, ocp, atDest); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, e.cp, moving, ana, issues.RelBlocks, mcp, aside); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Transfer(all, e.cp, moving, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	if got := crossNames(t, e, all, ocp, res.Issue.Number); len(got) != 1 || got[0] != "blocks mas" {
		t.Fatalf("la del tercero sigue: %v", got)
	}
	rel, err := e.svc.Relations(all, ocp, res.Issue.Number)
	if err != nil || len(rel.BlockedBy) != 1 || rel.BlockedBy[0].Number != atDest {
		t.Fatalf("la del destino, ya normal: %+v %v", rel, err)
	}
	if got := crossNames(t, e, all, e.cp, moving); len(got) != 0 {
		t.Fatalf("el original se queda sin ellas: %v", got)
	}
}

// Ninguna relación cruza organizaciones: ni al escribirla ni al traspasar un proyecto.
func TestCrossDependenciesNeverAcrossOrgs(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	all := conv.WithReadable(ctx, readsAll)
	ana := conv.User(e.ana.ID, "ana")
	other, ocp := e.second(t)
	a := e.create(t, e.cp, "A")
	x := e.create(t, ocp, "X")
	foreign := ocp
	foreign.OrgID = uuid.New()
	if err := e.svc.Relate(all, e.cp, a, ana, issues.RelBlocks, foreign, x); !errors.Is(err, issues.ErrCrossOrg) {
		t.Fatalf("otra organización: %v", err)
	}
	if err := e.svc.Relate(all, e.cp, a, ana, issues.RelBlocks, ocp, x); err != nil {
		t.Fatal(err)
	}
	org, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra-org", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE projects SET org_id = $1 WHERE id = $2", org.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM issue_cross_links").Scan(&left); err != nil || left != 0 {
		t.Fatalf("el traspaso las suelta: %d %v", left, err)
	}
	// y la base no admite escribir una que cruce
	if _, err := e.pool.Exec(ctx, "INSERT INTO issue_cross_links (kind, from_id, to_id, created_by) SELECT 'blocks', a.id, x.id, 'ana' FROM issues a, issues x WHERE a.title = 'A' AND x.title = 'X'"); err == nil {
		t.Fatal("la base admitió una relación entre organizaciones")
	}
}

// `bloqueado:si`, la marca de la lista y el aviso de desbloqueo cuentan los bloqueos de fuera solo para quien lee ese proyecto.
func TestCrossBlockersInListsAndNotice(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	_, ocp := e.second(t)
	mine, err := e.svc.Create(all, e.cp, ana, issues.CreateInput{Title: "Espera", Assignees: []string{"ana"}})
	if err != nil {
		t.Fatal(err)
	}
	theirs := e.create(t, ocp, "Frena")
	if err := e.svc.Relate(all, e.cp, mine.Number, ana, issues.RelBlockedBy, ocp, theirs); err != nil {
		t.Fatal(err)
	}
	blocked := func(ctx context.Context) (int, int) {
		t.Helper()
		res, err := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open bloqueado:si"))
		if err != nil {
			t.Fatal(err)
		}
		all, err := e.svc.List(ctx, e.cp, issues.ParseQuery("is:open"))
		if err != nil || len(all.Items) != 1 {
			t.Fatalf("lista: %d %v", len(all.Items), err)
		}
		return res.Total, all.Items[0].OpenBlockers
	}
	if total, open := blocked(all); total != 1 || open != 1 {
		t.Fatalf("quien lee los dos: %d %d", total, open)
	}
	if total, open := blocked(none); total != 0 || open != 0 {
		t.Fatalf("sin leer el otro: %d %d", total, open)
	}
	bot := conv.User(e.bot.ID, "robot")                                                          // cierra otra cuenta: a quien cierra no se le avisa
	e.svc.CanUserRead = func(_ context.Context, _, id uuid.UUID) bool { return id == e.proj.ID } // nadie lee el otro
	if err := e.svc.Close(all, ocp, theirs, bot, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if n := unblockedNotices(t, e); n != 0 {
		t.Fatalf("sin leer el que se cerró no hay aviso: %d", n)
	}
	if err := e.svc.Reopen(all, ocp, theirs, ana); err != nil {
		t.Fatal(err)
	}
	e.svc.CanUserRead = func(context.Context, uuid.UUID, uuid.UUID) bool { return true }
	if err := e.svc.Close(all, ocp, theirs, bot, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if n := unblockedNotices(t, e); n != 1 {
		t.Fatalf("aviso de desbloqueo: %d", n)
	}
}
