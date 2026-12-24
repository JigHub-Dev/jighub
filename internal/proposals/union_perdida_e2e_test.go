package proposals_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// jigd (o jighub) se corta justo al unir: el cambio entra y la respuesta no llega. La propuesta no puede quedarse «abierta».
type pierdeUnion struct{ *jigd.Client }

func perdida() error { return fmt.Errorf("%w: respuesta perdida", jigd.ErrUnavailable) }

func (p pierdeUnion) Graft(ctx context.Context, in jigd.GraftInput) (jigd.Grafted, error) {
	g, err := p.Client.Graft(ctx, in)
	if err == nil && strings.HasPrefix(in.Motive, "Unir ") {
		return jigd.Grafted{}, perdida()
	}
	return g, err
}

type pierdeLand struct{ sinTroncos }

func (p pierdeLand) Land(ctx context.Context, in jigd.LandInput) (jigd.Landed, error) {
	l, err := p.sinTroncos.Land(ctx, in)
	if err == nil && strings.HasPrefix(in.Motive, "Unir ") {
		return jigd.Landed{}, perdida()
	}
	return l, err
}

func TestRealMergeWithLostAnswerIsRecorded(t *testing.T) {
	for name, wrap := range map[string]func(*jigd.Client) proposals.Jig{
		"injerto": func(c *jigd.Client) proposals.Jig { return pierdeUnion{c} },
		"land":    func(c *jigd.Client) proposals.Jig { return pierdeLand{sinTroncos{c}} },
	} {
		t.Run(name, func(t *testing.T) {
			e := newRealEnv(t, map[string]string{"a.txt": "a\n"}, wrap)
			cp := e.svc.Project(e.ctx, e.p)
			is := issues.New(e.pool, e.q, e.cs, labels.New(e.q, e.cs))
			is.Jig = e.c
			if _, err := is.Create(e.ctx, cp, conv.User(e.carmen.ID, "carmen"), issues.CreateInput{Title: "x"}); err != nil {
				t.Fatal(err)
			}
			pr := e.propose("Cambia a.txt", map[string]string{"a.txt": "nuevo\n"})
			if _, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number), issues.Confirmado{Project: e.p.ID, Number: 1}); err == nil {
				t.Fatal("la respuesta se perdió: unir tenía que fallar")
			}
			// Lo que hace el vigilante: mete el cambio en su índice (ahí se reclama la marca) y repasa las propuestas.
			lr, err := e.c.Log(e.ctx, e.p.JigdProject, 0, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			for i := len(lr.Records) - 1; i >= 0; i-- {
				r := lr.Records[i]
				if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: int64(r.Tx), Parent: int64(r.Parent), Kind: r.Kind.Type,
					Agent: r.Agent, Motive: r.Motive, Task: r.Task, Folder: r.Folder, LandedAt: pgtype.Timestamptz{Time: r.Time().Add(2e9), Valid: true}}); err != nil {
					t.Fatal(err)
				}
			}
			if err := is.Reconcile(e.ctx, e.p, cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: lr.Tip}); err != nil {
				t.Fatal(err)
			}
			changed, err := e.svc.Reconcile(e.ctx, e.p)
			if err != nil || len(changed) != 1 || changed[0] != pr.Number {
				t.Fatalf("la unión perdida no se anotó: %v %v", changed, err)
			}
			got, err := e.svc.Get(e.ctx, e.p, pr.Number)
			if err != nil || got.State != proposals.StateMerged {
				t.Fatalf("la propuesta debía quedar unida: %+v %v", got.State, err)
			}
			if i, err := is.Get(e.ctx, cp, 1); err != nil || i.Open() {
				t.Fatalf("lo confirmado al unir debía cerrarse: %v", err)
			}
			if changed, err = e.svc.Reconcile(e.ctx, e.p); err != nil || len(changed) != 0 {
				t.Fatalf("la segunda pasada no tenía nada que hacer: %v %v", changed, err)
			}
		})
	}
}
