package proposals_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// LogQuery da del `log` de mentira los registros del tipo pedido.
func (f *fakeJig) LogQuery(_ context.Context, project string, q jigd.LogQuery) (jigd.LogPage, error) {
	var out jigd.LogPage
	for _, r := range f.records[project] {
		if r.Kind.Type == q.Kind {
			out.Records = append(out.Records, r)
		}
	}
	return out, nil
}

// Una dependencia que entró y se revirtió no cuenta como dentro: ni por el verificador (log de jig) ni con «Deshacer #N».
func TestDependeDeUnaRevertida(t *testing.T) {
	for name, verifier := range map[string]bool{"el verificador": true, "una propuesta que deshace": false} {
		t.Run(name, func(t *testing.T) {
			ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
			q := store.New(pool)
			setRole(t, q, p, carmen, "maintainer")
			first, err := svc.Create(ctx, p, ana, readme("uno"))
			if err != nil {
				t.Fatal(err)
			}
			second, err := svc.Create(ctx, p, ana, proposals.Input{Title: "Otra", Files: []proposals.FileInput{text("main.go", "package main\n\n// dos\n")}})
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.AddDependency(ctx, p, ana, second.Number, first.Number); err != nil {
				t.Fatal(err)
			}
			merged, err := svc.Merge(ctx, p, "/equipo/app", carmen, first.Number, revOf(ctx, svc, p, first.Number))
			if err != nil {
				t.Fatal(err)
			}
			of, undo := merged.Tx, merged.Tx+1
			if verifier {
				fj.records["app"] = []jigd.Record{{Tx: undo, Kind: jigd.Kind{Type: "revert", Of: &of}}}
			} else if err := q.AddProposalUndo(ctx, store.AddProposalUndoParams{ProposalID: first.ID, ProjectID: p.ID, Tx: int64(undo), OfTx: int64(of)}); err != nil {
				t.Fatal(err)
			}
			merge := func() error {
				_, err := svc.Merge(ctx, p, "/equipo/app", carmen, second.Number, revOf(ctx, svc, p, second.Number))
				return err
			}
			before := len(fj.lands)
			if err := merge(); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "se revirtió") {
				t.Fatalf("con la otra revertida: %v", err)
			}
			if len(fj.lands) != before {
				t.Fatalf("llegó a jig: %+v", fj.lands[before:])
			}
			if why := svc.AutoMergeBlocked(ctx, p, second); !strings.Contains(why, "se revirtió") {
				t.Fatalf("unir cuando pase: %q", why)
			}
			deps, err := svc.Dependencies(ctx, second)
			if err != nil || len(deps.Unmet()) != 1 || deps.Unmet()[0].State != proposals.StateReverted {
				t.Fatalf("lo que depende: %+v %v", deps, err)
			}
			falta, err := svc.ToMerge(ctx, p, second, proposals.Asker{User: carmen, Member: true, CanLand: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			said := false
			for _, n := range falta.Items {
				said = said || n.Key == "depends" && n.State == proposals.NeedBlocked && strings.Contains(n.Title, "se revirtió")
			}
			if !said {
				t.Fatalf("lo que falta no lo dice: %+v", falta.Items)
			}

			// Revertir la reversión la devuelve: vuelve a contar y se une.
			if verifier {
				fj.records["app"] = append(fj.records["app"], jigd.Record{Tx: undo + 1, Kind: jigd.Kind{Type: "revert", Of: &undo}})
				if err := merge(); err != nil {
					t.Fatalf("revertida la reversión: %v", err)
				}
			}
		})
	}
}
