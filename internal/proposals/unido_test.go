package proposals_test

import (
	"slices"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// joinedFork deja unida en el original una primera propuesta del derivado: «b» cambió y «mio» es nuevo.
func joinedFork(t *testing.T) pullEnv {
	t.Helper()
	e := newPullEnv(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "v1\n", "mio": "m\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "b", Op: "modify"}, {Path: "mio", Op: "add"}}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "Primera", Source: &proposals.SourceInput{Project: e.fork, From: 1, To: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Merge(e.ctx, e.orig, "/equipo/app", e.ana, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	return e
}

// again propone desde el derivado sin decir desde dónde y sin haber traído nada.
func (e pullEnv) again(t *testing.T) map[string]string {
	t.Helper()
	src, err := e.svc.ResolveSource(e.ctx, e.orig, e.ana, proposals.SourceAsk{Project: e.fork}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "Segunda", Source: src})
	if err != nil {
		t.Fatal(err)
	}
	return hashes(t, e, pr)
}

func TestProponerOtraVezLlevaElVolverAtrasYElBorradoDeLoYaUnido(t *testing.T) {
	e := joinedFork(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "x\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{} // desde el corte no queda ninguna diferencia
	got := e.again(t)
	deleted, ok := got["mio"]
	if len(got) != 2 || got["b"] != proposals.ContentHash([]byte("x\n")) || !ok || deleted != "" {
		t.Fatalf("volver atrás y borrar: %v", got)
	}
}

func TestProponerOtraVezSobreLoYaUnidoNoChoca(t *testing.T) {
	e := joinedFork(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "v2\n", "mio": "m\n"})
	got := e.again(t)
	if len(got) != 1 || got["b"] != proposals.ContentHash([]byte("v2\n")) {
		t.Fatalf("solo lo nuevo: %v", got)
	}
}

func TestTraerDespuesDeUnirNoChocaConLoQueSiguioCambiando(t *testing.T) {
	e := joinedFork(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "v2\n", "mio": "m\n"})
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "b", Op: "modify"}, {Path: "mio", Op: "add"}, {Path: "nuevo", Op: "add"}}}
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil || len(plan.Clashes) != 0 || len(plan.Files) != 2 {
		t.Fatalf("solo entra lo del original: %+v %v", plan, err)
	}
}

// El original renombró «b» y la propuesta se resolvió a mano en el nombre nuevo: al traer, el viejo se va solo, y lo que el
// derivado cambió después en él no se pierde.
func TestTraerTrasResolverAManoEnElNombreNuevo(t *testing.T) {
	e := newPullEnv(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "mio\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "b", Op: "modify"}}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "Primera", Source: &proposals.SourceInput{Project: e.fork, From: 1, To: 2}})
	if err != nil {
		t.Fatal(err)
	}
	e.jig.seed("app", map[string]string{"a": "1\n2\ntres\n", "nuevo": "del original\n", "b2": "x\n"})
	pr, err = e.svc.AddRevision(e.ctx, e.orig, e.ana, pr.Number, proposals.Input{FromEditor: true, RequireBase: true, BaseTx: 3,
		Files: []proposals.FileInput{{Path: "b2", Content: []byte("mio\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Merge(e.ctx, e.orig, "/equipo/app", e.ana, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "b2", OldPath: "b", Op: "rename"}, {Path: "nuevo", Op: "add"}}}
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	var got []string
	for _, f := range plan.Files {
		got = append(got, f.Op+" "+f.Path)
	}
	if err != nil || len(plan.Clashes) != 0 || !slices.Equal(got, []string{"modify a", "delete b", "add b2", "add nuevo"}) {
		t.Fatalf("se pone al día solo: %v %v %v", got, plan.Clashes, err)
	}
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "mio\ny mas\n"})
	plan, err = e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil || !slices.Equal(plan.Clashes, []string{"b"}) {
		t.Fatalf("lo de después no se borra: %+v %v", plan.Clashes, err)
	}
}
