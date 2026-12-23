package proposals_test

import (
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Una de debajo que entró y se revirtió no cuenta como dentro: la de arriba no se une, ni sola ni «cuando pase», y se puede
// quitar de la cadena.
func TestEncadenadaDeUnaRevertidaNoEntra(t *testing.T) {
	for name, verifier := range map[string]bool{"el verificador": true, "una propuesta que deshace": false} {
		t.Run(name, func(t *testing.T) {
			ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
			q := store.New(pool)
			setRole(t, q, p, carmen, "maintainer")
			low, err := svc.Create(ctx, p, ana, readme("uno"))
			if err != nil {
				t.Fatal(err)
			}
			high, err := svc.Create(ctx, p, ana, on(low.Number, "Encima", text("main.go", "package main\n// dos\n")))
			if err != nil {
				t.Fatal(err)
			}
			merged, err := svc.Merge(ctx, p, "/equipo/app", carmen, low.Number, revOf(ctx, svc, p, low.Number))
			if err != nil {
				t.Fatal(err)
			}
			of, undo := merged.Tx, merged.Tx+1
			if verifier {
				fj.records["app"] = []jigd.Record{{Tx: undo, Kind: jigd.Kind{Type: "revert", Of: &of}}}
			} else if err := q.AddProposalUndo(ctx, store.AddProposalUndoParams{ProposalID: low.ID, ProjectID: p.ID, Tx: int64(undo), OfTx: int64(of)}); err != nil {
				t.Fatal(err)
			}
			before := len(fj.lands)
			_, err = svc.Merge(ctx, p, "/equipo/app", carmen, high.Number, revOf(ctx, svc, p, high.Number))
			if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "se revirtió") || len(fj.lands) != before {
				t.Fatalf("con la de debajo revertida: %v", err)
			}
			high, err = svc.Get(ctx, p, high.Number)
			if err != nil {
				t.Fatal(err)
			}
			if why := svc.AutoMergeBlocked(ctx, p, high); !strings.Contains(why, "se revirtió") {
				t.Fatalf("unir cuando pase: %q", why)
			}
			chain, err := svc.Chain(ctx, p, high)
			if err != nil || chain.Reverted != low.Number || !chain.Waiting || !chain.Orphan {
				t.Fatalf("cadena: %+v %v", chain, err)
			}
			falta, err := svc.ToMerge(ctx, p, high, proposals.Asker{User: carmen, Member: true, CanLand: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			said := false
			for _, n := range falta.Items {
				said = said || n.Key == "chain" && n.State == proposals.NeedBlocked && strings.Contains(n.Title, "se revirtió")
			}
			if !said {
				t.Fatalf("lo que falta no lo dice: %+v", falta.Items)
			}
			free, err := svc.Unstack(ctx, p, ana, high.Number, high.Rev)
			if err != nil || free.Below != 0 {
				t.Fatalf("quitarla de la cadena: %+v %v", free, err)
			}
		})
	}
}
