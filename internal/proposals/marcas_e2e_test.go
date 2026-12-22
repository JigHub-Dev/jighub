package proposals_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Lo que se comprueba antes de gastar una marca de unión (issues/marks.go), con las fichas de un jigd de verdad: injerto, `land`
// sin tronco corto y unión retenida en una zona, con una copia ajena de la marca de por medio.
type sinTroncos struct{ *jigd.Client }

func (sinTroncos) TrunkCreate(_ context.Context, _ string, _ jigd.TrunkCreateInput) error {
	return &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "no caben más troncos"}
}

func TestRealMergeMarkClosesOnlyItsChange(t *testing.T) {
	for name, wrap := range map[string]func(*jigd.Client) proposals.Jig{
		"injerto": nil,
		"land":    func(c *jigd.Client) proposals.Jig { return sinTroncos{c} },
	} {
		t.Run(name, func(t *testing.T) {
			e := newRealEnv(t, map[string]string{
				"a.txt":         "a\n",
				"seg/clave.txt": "x\n",
				"jig.toml":      "[[approval.zones]]\nname = \"segura\"\npaths = [\"seg/**\"]\n",
			}, wrap)
			cp := e.svc.Project(e.ctx, e.p)
			is := issues.New(e.pool, e.q, e.cs, labels.New(e.q, e.cs))
			is.Jig = e.c
			for range 2 {
				if _, err := is.Create(e.ctx, cp, conv.User(e.carmen.ID, "carmen"), issues.CreateInput{Title: "x"}); err != nil {
					t.Fatal(err)
				}
			}
			var indexed uint64
			sync := func() {
				t.Helper()
				// El espejo se adelanta al vigilante: jig le pone git_commit a todo lo que exporta.
				if _, err := e.c.GitMirror(e.ctx, e.p.JigdProject, true); err != nil {
					t.Fatal(err)
				}
				lr, err := e.c.Log(e.ctx, e.p.JigdProject, 0, 0, 100)
				if err != nil {
					t.Fatal(err)
				}
				for i := len(lr.Records) - 1; i >= 0; i-- {
					r := lr.Records[i]
					if r.Tx <= indexed {
						continue
					}
					if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{ProjectID: e.p.ID, Tx: int64(r.Tx), Parent: int64(r.Parent), Kind: r.Kind.Type,
						Agent: r.Agent, Motive: r.Motive, Task: r.Task, Folder: r.Folder, LandedAt: pgtype.Timestamptz{Time: r.Time().Add(2e9), Valid: true}}); err != nil {
						t.Fatal(err)
					}
					indexed = r.Tx
				}
				if err := is.Reconcile(e.ctx, e.p, cp, issues.Verde{Pruebas: jigd.PruebasAMano, Tip: lr.Tip}); err != nil {
					t.Fatal(err)
				}
			}
			open := func(n int) bool {
				t.Helper()
				i, err := is.Get(e.ctx, cp, n)
				if err != nil {
					t.Fatal(err)
				}
				return i.Open()
			}
			merge := func(path string, closes int) (proposals.MergeResult, int) {
				t.Helper()
				pr := e.propose("Cambia "+path, map[string]string{path: "nuevo\n"})
				res, err := e.svc.Merge(e.ctx, e.p, "/equipo/app", e.carmen, pr.Number, revOf(e.ctx, e.svc, e.p, pr.Number), issues.Confirmado{Project: e.p.ID, Number: closes})
				if err != nil {
					t.Fatal(err)
				}
				return res, pr.Number
			}
			sync()
			merged, _ := merge("a.txt", 1)
			if merged.Pending {
				t.Fatalf("no debía retenerse: %+v", merged)
			}
			sync()
			if show, err := e.c.Show(e.ctx, e.p.JigdProject, merged.Tx); err != nil || show.GitCommit == nil || show.OriginCommit != nil {
				t.Fatalf("la unión debía estar ya en el espejo y no venir de git: %+v %v", show.Record, err)
			}
			if open(1) || !open(2) {
				t.Fatalf("unión inmediata: %v %v", open(1), open(2))
			}

			res, _ := merge("seg/clave.txt", 2)
			if !res.Pending {
				t.Fatalf("debía retenerse: %+v", res)
			}
			a, err := e.c.Approval(e.ctx, e.p.JigdProject, res.Detail)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.c.Land(e.ctx, jigd.LandInput{Project: e.p.JigdProject, Base: e.tip(), Agent: "eva", Task: "copia", Motive: a.Motive,
				Files: []jigd.LandFile{{Path: "eva.txt", Content: []byte("eva\n")}}}); err != nil {
				t.Fatal(err)
			}
			sync()
			if !open(2) {
				t.Fatal("la copia ajena cerró lo confirmado")
			}
			e.jd.Call("approve", map[string]any{"project": e.p.JigdProject, "id": res.Detail, "by": "duena"})
			sync()
			if open(2) {
				var s json.RawMessage = e.jd.Call("show", map[string]any{"project": e.p.JigdProject, "tx": indexed})
				t.Fatalf("la unión aprobada no cerró lo confirmado: %s", s)
			}
		})
	}
}
