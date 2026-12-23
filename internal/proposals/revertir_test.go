package proposals_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/deployments"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Deshacer una propuesta unida abre otra con lo contrario sobre la punta, conservando lo que entró después; si lo posterior tocó
// lo mismo no crea nada.
func TestProponerDeshacer(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	setRole(t, store.New(pool), p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("para deshacer"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ProposeRevert(ctx, p, ana, pr.Number, ""); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "ya unida") {
		t.Fatalf("sin unir: %v", err)
	}
	if _, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number)); err != nil {
		t.Fatal(err)
	}
	fj.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "README.md", Op: "modify"}}}

	undo, err := svc.ProposeRevert(ctx, p, ana, pr.Number, "rompía la portada")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := svc.Changes(ctx, undo, 0)
	if err != nil || len(changes) != 1 || changes[0].Path != "README.md" || !strings.Contains(changes[0].Diff, "-para deshacer") {
		t.Fatalf("lo contrario: %+v %v", changes, err)
	}
	if undo.State != proposals.StateOpen || !strings.HasPrefix(undo.Title, "Deshacer #") {
		t.Fatalf("propuesta: %+v", undo)
	}

	tree := map[string]string{}
	for k, v := range fj.trees["app"][fj.tips["app"]] {
		tree[k] = v
	}
	tree["README.md"] = "otra cosa\n"
	fj.seed("app", tree)
	if _, err := svc.ProposeRevert(ctx, p, ana, pr.Number, ""); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("choque: %v", err)
	}
}

// Unida la que deshace, y si su diff es el contrario, cuenta como una reversión del original: es lo que reabre sus issues.
func TestDeshacerUnidoCuentaComoReversion(t *testing.T) {
	ctx, svc, p, fj, ana, carmen, pool := newEnv(t)
	q := store.New(pool)
	setRole(t, q, p, carmen, "maintainer")
	pr, err := svc.Create(ctx, p, ana, readme("para deshacer"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := svc.Merge(ctx, p, "/equipo/app", carmen, pr.Number, revOf(ctx, svc, p, pr.Number))
	if err != nil {
		t.Fatal(err)
	}
	// El jigd de mentira contesta el mismo diff a todo: una línea que sale y entra es su propio contrario.
	fj.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "README.md", Op: "modify", Diff: "@@ -1 +1 @@\n-uno\n+uno\n", Added: 1, Removed: 1}}}
	undo, err := svc.ProposeRevert(ctx, p, ana, pr.Number, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Merge(ctx, p, "/equipo/app", carmen, undo.Number, revOf(ctx, svc, p, undo.Number))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := q.RevertsOf(ctx, store.RevertsOfParams{ProjectID: p.ID, Column2: []int64{int64(first.Tx)}})
	if err != nil || len(rows) != 1 || rows[0].Tx != int64(second.Tx) {
		t.Fatalf("reversiones de @%d: %+v %v", first.Tx, rows, err)
	}
	// «Dónde está» y la página del cambio (RevertsFrom y la cadena de troncos) lo dan también por revertido.
	from, err := q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(first.Tx)})
	if err != nil || deployments.Current(from, uint64(first.Tx), 0) != uint64(second.Tx) {
		t.Fatalf("deshecho @%d: %+v %v", first.Tx, from, err)
	}
	in, err := trunks.NewChain(nil, trunks.ProjectReverts(logVacio{}, q, p)).In(ctx, trunks.Principal, uint64(first.Tx))
	if err != nil || in.Has() {
		t.Fatalf("en principal: %+v %v", in, err)
	}
}

// logVacio es un jig sin reversiones propias.
type logVacio struct{}

func (logVacio) LogQuery(context.Context, string, jigd.LogQuery) (jigd.LogPage, error) {
	return jigd.LogPage{}, nil
}
