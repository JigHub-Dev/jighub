package proposals_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// seedTrunk deja en el derivado un tronco `v2` (nacimiento y un cambio suyo) y un `principal` distinto, para que leer del
// tronco equivocado se note.
func seedTrunk(e pullEnv) {
	born := map[string]string{"a": "1\n2\n3\n", "b": "x\n"}
	e.jig.seed("app~v2", born)
	e.jig.seed("app~v2", map[string]string{"a": "uno\n2\n3\n", "b": "x\n", "c": "del tronco\n"})
	e.jig.seed("app-ana", map[string]string{"a": "de principal\n", "b": "x\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "c", Op: "add"}}}
}

func hashes(t *testing.T, e pullEnv, pr proposals.Proposal) map[string]string {
	t.Helper()
	changes, err := e.svc.Changes(e.ctx, pr, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, c := range changes {
		out[c.Path] = c.NewHash
	}
	return out
}

func TestProponerDesdeUnTroncoDelDerivadoYActualizar(t *testing.T) {
	e := newPullEnv(t)
	seedTrunk(e)
	in := proposals.Input{Title: "Desde v2", Source: &proposals.SourceInput{Project: e.fork, Trunk: "v2", From: 1, To: 2}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, in)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Source == nil || pr.Source.Trunk != "v2" || pr.Source.From != 1 || pr.Source.To != 2 {
		t.Fatalf("origen: %+v", pr.Source)
	}
	// Lo que el original cambió después del corte se conserva: la mezcla es contra su punta.
	got := hashes(t, e, pr)
	if len(got) != 2 || got["a"] != proposals.ContentHash([]byte("uno\n2\ntres\n")) || got["c"] != proposals.ContentHash([]byte("del tronco\n")) {
		t.Fatalf("versión 1: %v", got)
	}

	e.jig.seed("app~v2", map[string]string{"a": "uno\n2\n3\n", "b": "x\n", "c": "más nuevo\n"})
	next, err := e.svc.AddRevision(e.ctx, e.orig, e.ana, pr.Number, proposals.Input{Source: &proposals.SourceInput{Project: e.fork, Trunk: "v2", From: 1, To: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if next.Rev != 2 || next.Source == nil || next.Source.Trunk != "v2" || next.Source.To != 3 {
		t.Fatalf("versión 2: %+v %+v", next, next.Source)
	}
	if got := hashes(t, e, next); got["c"] != proposals.ContentHash([]byte("más nuevo\n")) {
		t.Fatalf("versión 2: %v", got)
	}
}

func TestEnUnTroncoElRangoNoEmpiezaEnCero(t *testing.T) {
	e := newPullEnv(t)
	seedTrunk(e)
	for trunk, want := range map[string]string{"v2": "empieza en @1", "../otro": "no es válido"} {
		_, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "Todo", Source: &proposals.SourceInput{Project: e.fork, Trunk: trunk, From: 0, To: 2}})
		if !proposals.IsUserError(err) || !strings.Contains(err.Error(), want) {
			t.Errorf("tronco %q: %v", trunk, err)
		}
	}
}

// Un cambio que no cabe se dice en la página, no como un fallo de lectura.
func TestUnDerivadoConUnCambioQueNoCabeLoDice(t *testing.T) {
	e := newPullEnv(t)
	seedTrunk(e)
	create := func() error {
		_, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "Grande", Source: &proposals.SourceInput{Project: e.fork, From: 1, To: 3}})
		return err
	}

	// El tope cuenta lo que de verdad cambia: los archivos tienen que estar en @3 del derivado.
	var files []jigd.FileDiff
	tree := map[string]string{}
	for i := range proposals.MaxFiles + 1 {
		path := "f" + strconv.Itoa(i)
		files = append(files, jigd.FileDiff{Path: path, Op: "add"})
		tree[path] = path + "\n"
	}
	e.jig.seed("app-ana", tree)
	e.jig.diffs["app-ana"] = jigd.Diff{Files: files}
	if err := create(); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "admite hasta "+strconv.Itoa(proposals.MaxFiles)) {
		t.Errorf("demasiados archivos: %v", err)
	}

	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}}}
	e.jig.readErr = &jigd.ContentTooLarge{Path: "a", Max: proposals.MaxFileBytes}
	err := create()
	var big *jigd.ContentTooLarge
	if !proposals.IsUserError(err) || !errors.As(err, &big) || !strings.Contains(err.Error(), "a pesa más de 1024 KiB") {
		t.Errorf("archivo grande: %v", err)
	}
}
