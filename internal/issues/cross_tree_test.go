package issues_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Un sub-issue puede ser de otro proyecto de la organización: un solo padre, y quien no lee el otro proyecto no ve nada.
func TestCrossSubIssues(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	_, ocp := e.second(t)
	epic, local := e.create(t, e.cp, "Épica"), e.create(t, e.cp, "Padre local")
	piece := e.create(t, ocp, "Pieza en el otro")

	if err := e.svc.Relate(none, e.cp, epic, ana, issues.RelSubIssue, ocp, piece); !errors.Is(err, issues.ErrCrossRelation) {
		t.Fatalf("sin leer el otro: %v", err)
	}
	if err := e.svc.Relate(all, e.cp, epic, ana, issues.RelSubIssue, ocp, piece); err != nil {
		t.Fatal(err)
	}
	if got := crossNames(t, e, all, e.cp, epic); !slices.Equal(got, []string{"sub_issue otro"}) {
		t.Fatalf("del padre: %v", got)
	}
	if got := crossNames(t, e, all, ocp, piece); !slices.Equal(got, []string{"parent jighub"}) {
		t.Fatalf("del hijo: %v", got)
	}
	if got := crossNames(t, e, none, e.cp, epic); len(got) != 0 {
		t.Fatalf("sin leer el otro: %v", got)
	}
	// el avance del padre cuenta lo de fuera solo para quien lo lee
	if i, err := e.svc.Load(all, e.cp, epic); err != nil || i.SubTotal != 1 || i.SubClosed != 0 {
		t.Fatalf("avance de quien lee los dos: %+v %v", i, err)
	}
	if i, err := e.svc.Load(none, e.cp, epic); err != nil || i.SubTotal != 0 {
		t.Fatalf("avance sin leer el otro: %+v %v", i, err)
	}

	// un padre del propio proyecto sustituye al de fuera, y al revés
	if err := e.svc.SetParent(all, ocp, piece, ana, e.create(t, ocp, "Padre en su casa")); err != nil {
		t.Fatal(err)
	}
	if got := crossNames(t, e, all, e.cp, epic); len(got) != 0 {
		t.Fatalf("lo sustituyó el local: %v", got)
	}
	if err := e.svc.Relate(all, ocp, piece, ana, issues.RelParent, e.cp, local); err != nil {
		t.Fatal(err)
	}
	rel, err := e.svc.Relations(all, ocp, piece)
	if err != nil || rel.Parent != nil {
		t.Fatalf("el local se suelta: %+v %v", rel, err)
	}
	if err := e.svc.Relate(all, ocp, piece, ana, issues.RelParent, e.cp, epic); err != nil {
		t.Fatal(err)
	}
	if got := crossNames(t, e, all, ocp, piece); !slices.Equal(got, []string{"parent jighub"}) {
		t.Fatalf("un solo padre: %v", got)
	}
	if got := crossNames(t, e, all, e.cp, local); len(got) != 0 {
		t.Fatalf("el padre anterior se queda sin él: %v", got)
	}
	if err := e.svc.Unrelate(all, e.cp, epic, conv.User(e.ana.ID, "ana"), issues.RelSubIssue, ocp, piece); err != nil {
		t.Fatal(err)
	}
	if got := crossNames(t, e, all, ocp, piece); len(got) != 0 {
		t.Fatalf("quitada: %v", got)
	}
}

// Ni ciclos ni más de MaxDepth niveles juntando los dos proyectos; lo que pasa por un proyecto que no se lee no se delata.
func TestCrossSubIssueTreeRules(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	other, ocp := e.second(t)
	// cadena alternando proyectos hasta el máximo: a0 (aquí) > b1 (otro) > a2 (aquí) > ...
	projects := []conv.Project{e.cp, ocp}
	var chain []int
	for k := range issues.MaxDepth {
		chain = append(chain, e.create(t, projects[k%2], "Nivel"))
		if k > 0 {
			if err := e.svc.Relate(all, projects[k%2], chain[k], ana, issues.RelParent, projects[(k-1)%2], chain[k-1]); err != nil {
				t.Fatalf("nivel %d: %v", k+1, err)
			}
		}
	}
	last := projects[(issues.MaxDepth-1)%2]
	deeper := e.create(t, last, "Uno de más")
	if err := e.svc.SetParent(all, last, deeper, ana, chain[issues.MaxDepth-1]); !errors.Is(err, issues.ErrDepth) {
		t.Fatalf("demasiado hondo: %v", err)
	}
	// colgar la raíz de uno de sus descendientes
	if err := e.svc.Relate(all, e.cp, chain[0], ana, issues.RelParent, ocp, chain[1]); !errors.Is(err, issues.ErrParentCycle) {
		t.Fatalf("ciclo: %v", err)
	}
	if err := e.svc.SetParent(all, e.cp, chain[0], ana, chain[2]); !errors.Is(err, issues.ErrParentCycle) {
		t.Fatalf("ciclo con un padre del proyecto: %v", err)
	}
	blind := conv.WithReadable(context.Background(), func(_ context.Context, id uuid.UUID) bool { return id != other.ID })
	if err := e.svc.SetParent(blind, e.cp, chain[0], ana, chain[2]); err != nil {
		t.Fatalf("a quien no lee el otro no se le dice que hay ciclo: %v", err)
	}
}

// Árbol, avance y filtros cuentan lo de otro proyecto solo para quien lo lee. A quien no, ni el hijo oculto ni lo que cuelga de él
// (aunque vuelva a un proyecto que sí lee) le dejan hueco o recuento.
func TestCrossTreeAndProgressPrivacy(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	_, ocp := e.second(t)
	epic, own := e.create(t, e.cp, "Épica"), e.create(t, e.cp, "Pieza propia")
	hidden := e.create(t, ocp, "Secreto")
	below := e.create(t, e.cp, "Nieto bajo lo oculto")
	if err := e.svc.SetParent(all, e.cp, own, ana, epic); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, e.cp, epic, ana, issues.RelSubIssue, ocp, hidden); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, ocp, hidden, ana, issues.RelSubIssue, e.cp, below); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(all, e.cp, own, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}

	tree, err := e.svc.Tree(all, e.cp, epic)
	if err != nil || tree.Total != 3 || tree.Closed != 1 || tree.Own() != 1 || len(tree.Nodes) != 2 {
		t.Fatalf("árbol de quien lee los dos: %+v %v", tree, err)
	}
	if n := tree.Nodes[1]; n.Project != "otro" || n.Number != hidden || n.Total != 1 || n.Children[0].Project != "" || n.Children[0].ParentProject != "otro" {
		t.Fatalf("rama de fuera: %+v", n)
	}
	blind, err := e.svc.Tree(none, e.cp, epic)
	if err != nil || blind.Total != 1 || blind.Closed != 1 || len(blind.Nodes) != 1 || blind.More {
		t.Fatalf("árbol sin leer el otro: %+v %v", blind, err)
	}

	for name, c := range map[string]struct {
		ctx           context.Context
		total, closed int
		done          bool
	}{"lee los dos": {all, 2, 1, false}, "no lee el otro": {none, 1, 1, true}} {
		i, err := e.svc.Load(c.ctx, e.cp, epic)
		if err != nil || i.SubTotal != c.total || i.SubClosed != c.closed {
			t.Errorf("%s: ficha %d/%d %v", name, i.SubClosed, i.SubTotal, err)
		}
		list, err := e.svc.List(c.ctx, e.cp, issues.Query{Numbers: []int{epic}})
		if err != nil || len(list.Items) != 1 || list.Items[0].SubTotal != c.total || list.Items[0].SubClosed != c.closed {
			t.Errorf("%s: lista %+v %v", name, list.Items, err)
		}
		done, err := e.svc.List(c.ctx, e.cp, issues.Query{Children: "hechos"})
		if err != nil || (len(done.Items) == 1) != c.done || done.Total != len(done.Items) {
			t.Errorf("%s: hijos:hechos %d %+v %v", name, done.Total, done.Items, err)
		}
	}
}

// Un ciclo que pasa por un proyecto que quien lo crea no lee se admite: el árbol lo corta en vez de dar vueltas, se lea o no.
func TestCrossTreeCutsCycles(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	other, ocp := e.second(t)
	a, b := e.create(t, e.cp, "A"), e.create(t, e.cp, "B")
	x := e.create(t, ocp, "X")
	// a → x (otro) → b → a
	if err := e.svc.Relate(all, e.cp, a, ana, issues.RelSubIssue, ocp, x); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, ocp, x, ana, issues.RelSubIssue, e.cp, b); err != nil {
		t.Fatal(err)
	}
	blind := conv.WithReadable(context.Background(), func(_ context.Context, id uuid.UUID) bool { return id != other.ID })
	if err := e.svc.SetParent(blind, e.cp, a, ana, b); err != nil {
		t.Fatal(err)
	}
	tree, err := e.svc.Tree(all, e.cp, a)
	if err != nil || tree.Total != 2 || tree.More {
		t.Fatalf("con ciclo: %+v %v", tree, err)
	}
	if tree, err = e.svc.Tree(blind, e.cp, a); err != nil || tree.Total != 0 {
		t.Fatalf("sin leer el otro: %+v %v", tree, err)
	}
	if tree, err = e.svc.Tree(blind, e.cp, b); err != nil || tree.Total != 1 || tree.Nodes[0].Number != a {
		t.Fatalf("desde B: %+v %v", tree, err)
	}
}

// El aviso de «todos los sub-issues cerrados» de un padre no revela un hijo que quien lo tiene asignado no puede leer: ni por el
// texto ni por llegar cuando no toca.
func TestCrossSubsDoneNotice(t *testing.T) {
	for name, reads := range map[string]bool{"lee el hijo": true, "no lee el hijo": false} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			all := conv.WithReadable(context.Background(), readsAll)
			ana := conv.User(e.ana.ID, "ana")
			bot := conv.User(e.bot.ID, "robot") // cierra otra cuenta: a quien cierra no se le avisa
			other, ocp := e.second(t)
			e.svc.CanUserRead = func(_ context.Context, _, id uuid.UUID) bool { return reads || id != other.ID }
			epic, own := e.create(t, e.cp, "Épica"), e.create(t, e.cp, "Pieza propia")
			away := e.create(t, ocp, "Secreto")
			if err := e.svc.Assign(all, e.cp, epic, ana, "ana"); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.SetParent(all, e.cp, own, ana, epic); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.Relate(all, e.cp, epic, ana, issues.RelSubIssue, ocp, away); err != nil {
				t.Fatal(err)
			}
			count := func() (n int, leak bool) {
				rows, err := e.pool.Query(context.Background(), "SELECT excerpt FROM conv_notices WHERE kind = 'subs_done'")
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				for rows.Next() {
					var title string
					if err := rows.Scan(&title); err != nil {
						t.Fatal(err)
					}
					n++
					leak = leak || strings.Contains(title, "Secreto") || strings.Contains(title, "otro")
				}
				return n, leak
			}
			if err := e.svc.Close(all, e.cp, own, bot, issues.Resolved, 0); err != nil {
				t.Fatal(err)
			}
			first := 1
			if reads {
				first = 0 // le queda uno abierto, el de fuera
			}
			if n, leak := count(); n != first || leak {
				t.Fatalf("tras cerrar el propio: %d %v", n, leak)
			}
			if err := e.svc.Close(all, ocp, away, bot, issues.Resolved, 0); err != nil {
				t.Fatal(err)
			}
			if n, leak := count(); n != 1 || leak {
				t.Fatalf("tras cerrar el de fuera: %d %v", n, leak)
			}
		})
	}
}

// El mapa de dependencias trae lo de otros proyectos, y lo que haya que cerrar antes en ellos, solo para quien lo lee. Un ciclo que
// pasa por un proyecto que quien lo cierra no lee se admite, y el mapa termina.
func TestCrossDepMapPrivacyAndCycle(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	other, ocp := e.second(t)
	_, tcp := e.third(t)
	mine := e.create(t, e.cp, "Espera fuera")
	away, first := e.create(t, ocp, "Secreto que bloquea"), e.create(t, ocp, "Secreto de más atrás")
	start := e.create(t, tcp, "En el tercero")
	if err := e.svc.Relate(all, e.cp, mine, ana, issues.RelBlockedBy, ocp, away); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddBlocker(all, ocp, away, ana, first); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, ocp, first, ana, issues.RelBlockedBy, tcp, start); err != nil {
		t.Fatal(err)
	}
	m, err := e.svc.DepMap(all, e.cp, nil)
	if err != nil || len(m.Steps) != 4 || len(m.Nodes()) != 4 || m.Steps[0][0].Project != "mas" || m.Steps[3][0].Project != "" || m.More {
		t.Fatalf("quien lee todo: %+v %v", m, err)
	}
	if m, err = e.svc.DepMap(none, e.cp, nil); err != nil || len(m.Nodes()) != 0 || m.More {
		t.Fatalf("sin leer los otros: %+v %v", m, err)
	}
	// mine bloquea a `start`, puesto por quien no lee `otro`: no ve que así se cierra un ciclo
	blind := conv.WithReadable(context.Background(), func(_ context.Context, id uuid.UUID) bool { return id != other.ID })
	if err := e.svc.Relate(blind, e.cp, mine, ana, issues.RelBlocks, tcp, start); err != nil {
		t.Fatal(err)
	}
	if m, err = e.svc.DepMap(all, e.cp, nil); err != nil || len(m.Nodes()) != 4 {
		t.Fatalf("con ciclo: %+v %v", m, err)
	}
	// sin leer `otro`: solo mine → start, sin hueco donde estaba lo demás
	if m, err = e.svc.DepMap(blind, e.cp, nil); err != nil || len(m.Nodes()) != 2 || len(m.Steps) != 2 || m.Steps[0][0].Number != mine || m.Steps[1][0].Project != "mas" {
		t.Fatalf("con ciclo y sin leer el otro: %+v %v", m, err)
	}
}
