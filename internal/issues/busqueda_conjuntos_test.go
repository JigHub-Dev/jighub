package issues_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// `etiqueta:`, `comenta:` y `participa:`: lo borrado y lo oculto no cuentan, el mismo número de otro proyecto no se cuela y lo
// transferido se encuentra en destino.
func TestBuscarPorConjuntos(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	beto := conv.User(e.newUser(t, "beto").ID, "beto")
	_, ocp := e.second(t)
	ls := labels.New(e.q, e.conv)
	label := func(name string) labels.Label {
		t.Helper()
		l, err := ls.Create(ctx, e.cp, true, labels.Input{Name: name, Color: "111111"}) // de la organización: viaja al transferir
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	bug, ui := label("conjunto-bug"), label("conjunto-ui")
	for range 5 {
		e.create(t, e.cp, "de aquí")
		e.create(t, ocp, "de allí")
	}
	put := func(n int, ids ...labels.Label) {
		t.Helper()
		for _, l := range ids {
			if _, err := ls.Apply(ctx, issues.Subject(e.cp, n), l.ID, ana); err != nil {
				t.Fatal(err)
			}
		}
	}
	put(1, bug, ui)
	put(2, bug)
	put(3, ui)
	put(5, bug, ui)
	comment := func(n int, body string) (del func() error, hide func() error) {
		t.Helper()
		c, err := e.conv.AddComment(ctx, issues.Subject(e.cp, n), beto, conv.CommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return func() error { return e.conv.DeleteComment(ctx, c.ID, beto) },
			func() error { _, _, err := e.conv.HideComment(ctx, c.ID, ana, "spam"); return err }
	}
	comment(2, "a la vista")
	comment(2, "otro a la vista")
	borrar, _ := comment(3, "este se borra")
	_, ocultar := comment(4, "este se oculta")
	if err := borrar(); err != nil {
		t.Fatal(err)
	}
	if err := ocultar(); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, 5, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}

	check := func(cp conv.Project, q string, want ...int) {
		t.Helper()
		found, total, err := e.svc.ProjectPage(ctx, cp, issues.ParseQuery(q), 0, 20)
		if err != nil || total != len(found) {
			t.Fatalf("%q: %d %d %v", q, total, len(found), err)
		}
		var got []int
		for _, i := range found {
			got = append(got, i.Number)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%q = %v, quería %v", q, got, want)
		}
		open, closed, err := e.svc.Counts(ctx, []conv.Project{cp}, issues.ParseQuery(q))
		n := open + closed
		if issues.ParseQuery(q).State == "open" { // Counts no mira el estado: con is:open la lista es la de los abiertos
			n = open
		}
		if err != nil || n != len(want) {
			t.Errorf("%q cuenta %d+%d, quería %d: %v", q, open, closed, len(want), err)
		}
	}
	check(e.cp, "etiqueta:conjunto-bug", 1, 2, 5)
	check(e.cp, "etiqueta:CONJUNTO-BUG etiqueta:conjunto-bug", 1, 2, 5) // pedir dos veces la misma no pide dos
	check(e.cp, "etiqueta:conjunto-bug etiqueta:conjunto-ui", 1, 5)
	check(e.cp, "is:open etiqueta:conjunto-bug", 1, 2) // el cerrado sigue en el recuento de cerrados
	check(e.cp, "etiqueta:conjunto-bug etiqueta:no-existe")
	check(e.cp, "etiqueta:conjunto-bug -etiqueta:conjunto-ui", 2)
	check(ocp, "etiqueta:conjunto-bug") // los mismos números en otro proyecto no tienen la etiqueta
	check(e.cp, "comenta:beto", 2)
	check(e.cp, "participa:beto", 2)
	check(e.cp, "participa:ana", 1, 2, 3, 4, 5)
	check(ocp, "comenta:beto")

	res, err := e.svc.Transfer(ctx, e.cp, 2, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	check(ocp, "etiqueta:conjunto-bug", res.Issue.Number)
	check(ocp, "comenta:beto", res.Issue.Number)
	check(ocp, "participa:beto", res.Issue.Number)
}
