package proposals_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Unir no lee el mensaje del cambio: `fixes #1` en el título, la descripción, el nombre visible, el del agente y el de la
// organización no cierra nada; cierra solo lo que quien une confirmó, también si el cambio entra más tarde por una zona protegida.
func TestMergeClosesOnlyTheConfirmed(t *testing.T) {
	e := newTrunkEnv(t)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, "UPDATE users SET display_name = 'fixes #1, #2' WHERE id = $1", e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE organizations SET name = 'fixes #1' WHERE id = $1", e.p.OrgID); err != nil {
		t.Fatal(err)
	}
	cp := e.svc.Project(ctx, e.p)
	is := issues.New(e.pool, e.q, e.cs, labels.New(e.q, e.cs))
	for _, title := range []string{"Uno", "Dos", "Tres", "Cuatro"} {
		if _, err := is.Create(ctx, cp, conv.User(e.carmen.ID, "carmen"), issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	shows := map[uint64]jigd.Show{} // lo que jig sabe de cada @N
	is.Jig = motor{e.tj, shows}
	notes := map[uint64]string{}
	is.Notes = func(_ context.Context, _ string, tx uint64) (string, error) { return notes[tx], nil }
	sync := func(tip uint64) {
		t.Helper()
		if err := is.Reconcile(ctx, e.p, cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: tip}); err != nil {
			t.Fatal(err)
		}
	}
	sync(0)
	enter := func(tx int64, agent, motive, note string) {
		t.Helper()
		notes[uint64(tx)] = note
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent,
			Motive: motive, Task: "t", Folder: "f", HasNotes: true, LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: e.p.ID, IndexedTip: tx}); err != nil { // el índice, sin huecos
			t.Fatal(err)
		}
		sync(uint64(tx))
	}
	check := func(want ...bool) {
		t.Helper()
		for n, open := range want {
			i, err := is.Get(ctx, cp, n+1)
			if err != nil || i.Open() != open {
				t.Fatalf("#%d abierto = %v, quería %v (%v)", n+1, i.Open(), open, err)
			}
		}
	}
	// La propuesta comparte numeración con los issues.
	pr := e.propose("fixes #1", proposals.FileInput{Path: "a.txt", Content: []byte("a\n")})
	sub := proposals.Subject(cp, pr.Number)
	if err := e.cs.SetDescription(ctx, sub, conv.User(e.ana.ID, "ana"), "fixes #1 y cierra #3"); err != nil {
		t.Fatal(err)
	}
	if text, err := e.svc.MergeText(ctx, e.p, pr); err != nil || len(issues.Mentions(text, "app", "equipo")) != 2 {
		t.Fatalf("lo que se le enseña a quien une: %q %v", text, err)
	}
	res, err := e.svc.Merge(ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(ctx, e.svc, e.p, pr.Number), issues.Confirmado{Project: e.p.ID, Number: 3})
	if err != nil {
		t.Fatal(err)
	}
	g := e.tj.grafts[len(e.tj.grafts)-1]
	shows[res.Tx] = grafted("carmen", g)
	enter(int64(res.Tx), "fixes #1", g.Motive, g.Notes)
	check(true, true, false, true)

	// Retenida por una zona protegida: entra después y cierra lo mismo que se confirmó al unir.
	pr = e.propose("fixes #1 otra", proposals.FileInput{Path: "b.txt", Content: []byte("b\n")})
	e.tj.holdBy = "A7"
	res, err = e.svc.Merge(ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(ctx, e.svc, e.p, pr.Number), issues.Confirmado{Project: e.p.ID, Number: 4})
	if err != nil || !res.Pending {
		t.Fatalf("debía quedar retenida: %+v %v", res, err)
	}
	check(true, true, false, true)
	g = e.tj.grafts[len(e.tj.grafts)-1]
	// Quien lee el motivo en la aprobación pendiente lo copia en un cambio suyo: no gasta la marca.
	shows[10] = jigd.Show{Record: jigd.Record{Tx: 10, Agent: "eva"}}
	enter(10, "eva", g.Motive, "")
	check(true, true, false, true)
	at := uint64(20)
	e.tj.approvals["A7"] = jigd.Approval{ID: "A7", State: "landed", Tx: &at}
	shows[20] = grafted("carmen", g)
	enter(20, "carmen", g.Motive, g.Notes)
	check(true, true, false, false)

	// Rechazada en la zona: su motivo, copiado a mano, ya no cierra lo que se había confirmado.
	pr = e.propose("tercera", proposals.FileInput{Path: "c.txt", Content: []byte("c\n")})
	e.tj.holdBy = "A8"
	if _, err := e.svc.Merge(ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(ctx, e.svc, e.p, pr.Number), issues.Confirmado{Project: e.p.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	g = e.tj.grafts[len(e.tj.grafts)-1]
	e.tj.approvals["A8"] = jigd.Approval{ID: "A8", State: "rejected"}
	if _, err := e.svc.Reconcile(ctx, e.p); err != nil {
		t.Fatal(err)
	}
	enter(21, "carmen", g.Motive, g.Notes)
	check(true, true, false, false)
}

// motor responde a lo que se comprueba antes de gastar una marca (issues.Motor) con las fichas que ponga la prueba.
type motor struct {
	*trunkJig
	shows map[uint64]jigd.Show
}

func (m motor) Show(_ context.Context, _ string, tx uint64) (jigd.Show, error) {
	return m.shows[tx], nil
}

func (m motor) DiffStat(context.Context, string, uint64) (jigd.Diff, error) {
	return jigd.Diff{}, nil
}

func grafted(agent string, g jigd.GraftInput) jigd.Show {
	trunk, rest, _ := strings.Cut(g.Source, "@")
	to, _ := strconv.ParseUint(rest[strings.LastIndex(rest, "@")+1:], 10, 64)
	return jigd.Show{Record: jigd.Record{Agent: agent}, ServerSaw: jigd.ServerSaw{GraftedFrom: &jigd.GraftFrom{Trunk: trunk, To: to}}}
}
