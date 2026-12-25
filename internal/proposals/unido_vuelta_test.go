package proposals_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/udiff"
)

// treeJig es el jig de mentira con el diff calculado de sus árboles, para ir y volver sin decirle qué cambió cada vez.
type treeJig struct{ *fakeJig }

func (j treeJig) DiffRange(ctx context.Context, project string, from, to uint64, _ string, _ bool) (jigd.Diff, error) {
	a, b := j.trees[project][from], j.trees[project][to]
	paths := slices.Sorted(maps.Keys(a))
	paths = append(paths, slices.Collect(maps.Keys(b))...)
	slices.Sort(paths)
	var d jigd.Diff
	for _, path := range slices.Compact(paths) {
		was, had := a[path]
		is, has := b[path]
		if had == has && was == is {
			continue
		}
		f := jigd.FileDiff{Path: path, Op: "modify", Diff: udiff.Make(ctx, was, is).Text}
		switch {
		case !had:
			f.Op = "add"
		case !has:
			f.Op = "delete"
		}
		d.Files = append(d.Files, f)
	}
	return d, nil
}

func (j treeJig) DiffAll(ctx context.Context, project string, tx any) (jigd.Diff, error) {
	n := tx.(uint64)
	return j.DiffRange(ctx, project, n-1, n, "", true)
}

const absent = "\x00absent"

// doc deja una línea por nombre; cambiar l1, l4 o l7 son cambios separados, y l2 queda pegada a l1.
func doc(changes ...string) string {
	lines := []string{"l1", "l2", "l3", "l4", "l5", "l6", "l7"}
	for _, c := range changes {
		lines[c[1]-'1'] = c
	}
	return strings.Join(lines, "\n") + "\n"
}

// newRound es newPullEnv con «doc» en los dos proyectos desde el corte y el diff de verdad.
func newRound(t *testing.T) pullEnv {
	t.Helper()
	e := newPullEnv(t)
	for _, tree := range []map[string]string{e.jig.trees["app"][1], e.jig.trees["app"][2], e.jig.trees["app-ana"][1]} {
		tree["doc"] = doc()
	}
	q := store.New(e.pool)
	cs := conv.New(e.pool, q)
	e.svc = proposals.New(e.pool, q, treeJig{e.jig}, cs, nil)
	cs.Register(e.svc.Kind())
	return e
}

// put entra un cambio directo en el proyecto.
func (e pullEnv) put(project string, changes map[string]string) {
	tree := maps.Clone(e.jig.trees[project][e.jig.tips[project]])
	for path, content := range changes {
		if content == absent {
			delete(tree, path)
			continue
		}
		tree[path] = content
	}
	e.jig.seed(project, tree)
}

func (e pullEnv) tip(project, path string) string {
	if c, ok := e.jig.trees[project][e.jig.tips[project]][path]; ok {
		return c
	}
	return absent
}

// propose propone desde el derivado sin decir desde dónde.
func (e pullEnv) propose(t *testing.T) (proposals.Proposal, error) {
	t.Helper()
	src, err := e.svc.ResolveSource(e.ctx, e.orig, e.ana, proposals.SourceAsk{Project: e.fork}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "Del derivado", Source: src})
}

// join propone lo del derivado y lo une; el original queda con eso.
func (e pullEnv) join(t *testing.T) proposals.Proposal {
	t.Helper()
	pr, err := e.propose(t)
	if err != nil {
		t.Fatal(err)
	}
	e.merge(t, e.orig, pr)
	pr, err = e.svc.Get(e.ctx, e.orig, pr.Number)
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func (e pullEnv) merge(t *testing.T, p store.Project, pr proposals.Proposal) {
	t.Helper()
	if _, err := e.svc.Merge(e.ctx, p, "/equipo/"+p.Slug, e.ana, pr.Number, pr.Rev); err != nil {
		t.Fatal(err)
	}
}

// undo une «Deshacer #number» en p.
func (e pullEnv) undo(t *testing.T, p store.Project, number int) proposals.Proposal {
	t.Helper()
	pr, err := e.svc.ProposeRevert(e.ctx, p, e.ana, number, "")
	if err != nil {
		t.Fatal(err)
	}
	e.merge(t, p, pr)
	return pr
}

func (e pullEnv) pull(t *testing.T) {
	t.Helper()
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil || len(plan.Clashes) != 0 {
		t.Fatalf("traer: %+v %v", plan, err)
	}
	in := request(nil)
	in.From, in.To = plan.From, plan.To
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, in); err != nil {
		t.Fatal(err)
	}
}

// proposes comprueba que proponer ahora deja el original exactamente con `want` y que no toca ninguna otra ruta. Sin `want`,
// que no hay nada que proponer.
func (e pullEnv) proposes(t *testing.T, want map[string]string) {
	t.Helper()
	pr, err := e.propose(t)
	if len(want) == 0 {
		if !proposals.IsUserError(err) {
			t.Fatalf("no debía haber nada que proponer: %v %v", hashes(t, e, pr), err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	expect := map[string]string{}
	for path, content := range want {
		expect[path] = ""
		if content != absent {
			expect[path] = proposals.ContentHash([]byte(content))
		}
	}
	if got := hashes(t, e, pr); !maps.Equal(got, expect) {
		e.merge(t, e.orig, pr)
		t.Fatalf("proponer: %v; quería %v; al unir, doc = %q", got, want, e.tip("app", "doc"))
	}
}

// joinedDoc deja unido en el original un cambio del derivado: l1 de «doc» y el archivo «mio».
func joinedDoc(t *testing.T) (pullEnv, proposals.Proposal) {
	t.Helper()
	e := newRound(t)
	e.put("app-ana", map[string]string{"doc": doc("L1"), "mio": "m\n"})
	return e, e.join(t)
}

var backToCut = map[string]string{"doc": doc(), "mio": absent}

func TestProponerTrasDeshacerYReponerEnElOriginal(t *testing.T) {
	for name, restore := range map[string]func(t *testing.T, e pullEnv, undone proposals.Proposal){
		"deshacer el deshacer": func(t *testing.T, e pullEnv, undone proposals.Proposal) { e.undo(t, e.orig, undone.Number) },
		"cambio directo": func(_ *testing.T, e pullEnv, _ proposals.Proposal) {
			e.put("app", map[string]string{"doc": doc("L1"), "mio": "m\n"})
		},
	} {
		for _, pulled := range []bool{false, true} {
			t.Run(name+map[bool]string{true: ", con traer"}[pulled], func(t *testing.T) {
				e, first := joinedDoc(t)
				if pulled {
					e.pull(t)
				}
				undone := e.undo(t, e.orig, first.Number)
				restore(t, e, undone)
				if e.tip("app", "doc") != doc("L1") || e.tip("app", "mio") != "m\n" {
					t.Fatalf("el original no quedó repuesto: %q %q", e.tip("app", "doc"), e.tip("app", "mio"))
				}
				// El derivado quita lo suyo: la propuesta tiene que llevarlo.
				e.put("app-ana", backToCut)
				e.proposes(t, backToCut)
			})
		}
	}
}

func TestProponerTrasDeshacerEnElOriginal(t *testing.T) {
	t.Run("sin más cambios se vuelve a proponer", func(t *testing.T) {
		e, first := joinedDoc(t)
		e.undo(t, e.orig, first.Number)
		e.proposes(t, map[string]string{"doc": doc("L1"), "mio": "m\n"})
	})
	t.Run("el derivado también lo quita", func(t *testing.T) {
		e, first := joinedDoc(t)
		e.undo(t, e.orig, first.Number)
		e.put("app-ana", backToCut)
		e.proposes(t, nil)
	})
	t.Run("con traer no se repone lo deshecho", func(t *testing.T) {
		e, first := joinedDoc(t)
		e.pull(t)
		e.undo(t, e.orig, first.Number)
		e.proposes(t, nil)
	})
}

// El derivado deshace su propia propuesta, ya unida en el original: proponer lleva la vuelta atrás.
func TestProponerTrasDeshacerEnElDerivado(t *testing.T) {
	for _, pulled := range []bool{false, true} {
		t.Run(map[bool]string{false: "sin traer", true: "con traer"}[pulled], func(t *testing.T) {
			e := newRound(t)
			own, err := e.svc.Create(e.ctx, e.fork, e.ana, proposals.Input{Title: "En casa", BaseTx: 1, Files: []proposals.FileInput{
				{Path: "doc", Content: []byte(doc("L1"))}, {Path: "mio", Content: []byte("m\n")}}})
			if err != nil {
				t.Fatal(err)
			}
			e.merge(t, e.fork, own)
			e.join(t)
			if pulled {
				e.pull(t)
			}
			e.undo(t, e.fork, own.Number)
			e.proposes(t, backToCut)
		})
	}
}

// El original tiene además un cambio propio en el mismo archivo y quita por su cuenta lo que se le unió.
func TestProponerCuandoElOriginalQuitaLoUnidoYConservaLoSuyo(t *testing.T) {
	setup := func(t *testing.T, own string) (pullEnv, proposals.Proposal) {
		t.Helper()
		e := newRound(t)
		e.put("app", map[string]string{"doc": doc(own)})
		e.put("app-ana", map[string]string{"doc": doc("L1")})
		pr := e.join(t)
		if e.tip("app", "doc") != doc("L1", own) {
			t.Fatalf("unido: %q", e.tip("app", "doc"))
		}
		return e, pr
	}
	t.Run("sin tocarlo", func(t *testing.T) {
		e, _ := setup(t, "O7")
		e.put("app", map[string]string{"doc": doc("O7")})
		e.proposes(t, map[string]string{"doc": doc("L1", "O7")})
	})
	t.Run("con otro cambio suyo", func(t *testing.T) {
		e, _ := setup(t, "O7")
		e.put("app", map[string]string{"doc": doc("O7")})
		e.put("app-ana", map[string]string{"doc": doc("L1", "L4")})
		e.proposes(t, map[string]string{"doc": doc("L1", "L4", "O7")})
	})
	t.Run("con «Deshacer»", func(t *testing.T) {
		e, pr := setup(t, "O7")
		e.put("app", map[string]string{"doc": doc("L1", "O7", "O5")})
		e.undo(t, e.orig, pr.Number)
		e.proposes(t, map[string]string{"doc": doc("L1", "O5", "O7")})
	})
	// Pegado a lo unido, por líneas no se sabe: lo dice la reversión apuntada, y mezclarlo solo ya no se puede.
	t.Run("con «jig revert» y su cambio pegado", func(t *testing.T) {
		e := newRound(t)
		e.put("app-ana", map[string]string{"doc": doc("L1")})
		pr := e.join(t)
		e.put("app", map[string]string{"doc": doc("O2")})
		of := int64(pr.MergedTx)
		if err := store.New(e.pool).UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{
			ProjectID: e.orig.ID, Tx: int64(e.jig.tips["app"]), Parent: of, Kind: "revert", OfTx: &of, Agent: "jig",
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.propose(t); err == nil || !strings.Contains(err.Error(), "doc") {
			t.Fatalf("debía chocar, no callarlo: %v", err)
		}
	})
	t.Run("con traer antes de quitarlo", func(t *testing.T) {
		e, _ := setup(t, "O7")
		e.pull(t)
		e.put("app", map[string]string{"doc": doc("O7")})
		e.put("app-ana", map[string]string{"doc": doc("L1", "L4", "O7")})
		// Lo traído es el punto común: la propuesta no repone lo que el original quitó después.
		e.proposes(t, map[string]string{"doc": doc("L4", "O7")})
	})
	t.Run("traer después de «Deshacer» conserva lo del derivado", func(t *testing.T) {
		e, pr := setup(t, "O7")
		e.put("app", map[string]string{"doc": doc("L1", "O7", "O5")})
		e.undo(t, e.orig, pr.Number)
		e.pull(t)
		if got := e.tip("app-ana", "doc"); got != doc("L1", "O5", "O7") {
			t.Fatalf("derivado: %q", got)
		}
	})
}

// Quitar a mano parte de lo unido es un cambio más del original: traer lo lleva al derivado, y después ya no se propone.
func TestTraerLlevaLoQueElOriginalQuitaDeLoUnido(t *testing.T) {
	e := newRound(t)
	e.put("app-ana", map[string]string{"doc": doc("L1", "L4")})
	e.join(t)
	e.put("app", map[string]string{"doc": doc("L1")})
	e.pull(t)
	if got := e.tip("app-ana", "doc"); got != doc("L1") {
		t.Fatalf("derivado: %q", got)
	}
	e.proposes(t, nil)
}

// El original quita y repone; el derivado, que ya lo había quitado, no lo recupera al traer.
func TestTraerNoDevuelveLoQueElDerivadoQuitoSiElOriginalSoloLoRepuso(t *testing.T) {
	e, first := joinedDoc(t)
	undone := e.undo(t, e.orig, first.Number)
	e.undo(t, e.orig, undone.Number)
	e.put("app-ana", backToCut)
	e.put("app", map[string]string{"doc": doc("L1", "O7")})
	e.pull(t)
	// Sigue sin lo suyo: del original solo entra su línea nueva.
	if got, mio := e.tip("app-ana", "doc"), e.tip("app-ana", "mio"); got != doc("O7") || mio != absent {
		t.Fatalf("derivado: %q %q", got, mio)
	}
}

// De dos cambios unidos, el original quita uno: se vuelve a proponer ese, sin choques con el otro.
func TestProponerCuandoElOriginalQuitaUnoDeDosUnidos(t *testing.T) {
	setup := func(t *testing.T) pullEnv {
		t.Helper()
		e, _ := joinedDoc(t)
		e.put("app-ana", map[string]string{"doc": doc("L1", "L4")})
		e.join(t)
		return e
	}
	t.Run("el segundo", func(t *testing.T) {
		e := setup(t)
		e.put("app", map[string]string{"doc": doc("L1", "O7")})
		e.proposes(t, map[string]string{"doc": doc("L1", "L4", "O7")})
	})
	t.Run("el primero", func(t *testing.T) {
		e := setup(t)
		e.put("app", map[string]string{"doc": doc("L4", "O7")})
		e.proposes(t, map[string]string{"doc": doc("L1", "L4", "O7")})
	})
}

func TestProponerLoBorradoYAnadidoQueElOriginalRepone(t *testing.T) {
	e := newRound(t)
	e.put("app-ana", map[string]string{"b": absent, "mio": "m\n"})
	e.join(t)
	e.put("app", map[string]string{"b": "x\n", "mio": absent})
	e.proposes(t, map[string]string{"b": absent, "mio": "m\n"})
}

// Lo que el original o el derivado siguen cambiando encima de lo unido no se toma por quitado: ni se repone ni choca.
func TestProponerSigueDesdeLoUnidoAunqueCambieEncima(t *testing.T) {
	t.Run("el original reescribe la línea", func(t *testing.T) {
		e, _ := joinedDoc(t)
		e.put("app", map[string]string{"doc": doc("O1")})
		e.proposes(t, nil)
	})
	t.Run("el original añade pegado", func(t *testing.T) {
		e, _ := joinedDoc(t)
		e.put("app", map[string]string{"doc": doc("L1", "O2")})
		e.proposes(t, nil)
	})
	t.Run("el derivado quita parte y sigue", func(t *testing.T) {
		e := newRound(t)
		e.put("app-ana", map[string]string{"doc": doc("L1", "L4")})
		e.join(t)
		e.put("app-ana", map[string]string{"doc": doc("M1")})
		e.join(t)
		e.put("app-ana", map[string]string{"doc": doc("N1")})
		e.proposes(t, map[string]string{"doc": doc("N1")})
	})
}
