package issues_test

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// La búsqueda por texto sale de issue_search, que mantienen disparadores: tiene que dar el título, los comentarios a la vista y
// el número, y seguir al día al borrar, ocultar, dejar pendiente, editar, renombrar y transferir.
func TestBuscarPorTexto(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	betoID := e.newUser(t, "beto").ID
	beto := conv.User(betoID, "beto")
	_, ocp := e.second(t)
	for n := 1; n <= 12; n++ {
		e.create(t, e.cp, "tema "+strconv.Itoa(n))
	}
	e.create(t, ocp, "tema de allí")
	comment := func(cp conv.Project, n int, body string) uuid.UUID {
		t.Helper()
		c, err := e.conv.AddComment(ctx, issues.Subject(cp, n), beto, conv.CommentInput{Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(ps []conv.Project, text string, want ...int) {
		t.Helper()
		q := issues.Query{Text: text}
		found, total, err := e.svc.SearchPage(ctx, ps, q, 0, 20)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		var got []int
		for _, i := range found {
			got = append(got, i.Number)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) || total != len(want) {
			t.Errorf("%q = %v (total %d), quería %v", text, got, total, want)
		}
		open, closed, err := e.svc.Counts(ctx, ps, q)
		if err != nil || open+closed != len(want) {
			t.Errorf("%q cuenta %d+%d, quería %d: %v", text, open, closed, len(want), err)
		}
	}
	here, there := []conv.Project{e.cp}, []conv.Project{ocp}
	all := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}

	comment(e.cp, 1, "Manzana Ñandú a la vista")
	deleted := comment(e.cp, 2, "manzana borrada")
	hidden := comment(e.cp, 3, "manzana oculta")
	pending := comment(e.cp, 4, "manzana pendiente")
	comment(e.cp, 5, `vale 100%_real\x`)
	edited := comment(e.cp, 6, "como estaba antes")
	comment(ocp, 1, "manzana ajena")
	if err := e.conv.DeleteComment(ctx, deleted, beto); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.conv.HideComment(ctx, hidden, ana, "spam"); err != nil {
		t.Fatal(err)
	}
	// Solo las revisiones dejan comentarios pendientes: aquí se marca a mano.
	exec(`UPDATE conv_comments SET pending_by = $2, anchor_tx = 1, anchor_path = 'a', anchor_side = 'new', anchor_line = 1 WHERE id = $1`, pending, betoID)
	if _, err := e.conv.EditComment(ctx, edited, beto, "como quedó después"); err != nil {
		t.Fatal(err)
	}

	check(here, "manzana", 1)       // ni la borrada, ni la oculta, ni la pendiente, ni la del otro proyecto
	check(there, "manzana", 1)      // el mismo número en otro proyecto es otro issue
	check(here, "ajena")            // lo de otro proyecto
	check(here, "MANZANA ñANDÚ", 1) // sin distinguir mayúsculas
	check(here, "tema", all...)     // una palabra común
	check(here, `100%_real\x`, 5)   // ni % ni _ ni \ son comodines
	check(here, "%", 5)
	check(here, "_", 5)
	check(here, "antes")
	check(here, "después", 6)
	check(here, "#12", 12)
	check(here, "#2", 2)
	check(here, "#012")
	check(here, "no está en ninguno")

	// Sin ninguna coincidencia no sale nada por ninguna entrada: la lista vacía no puede tomarse por «sin filtrar».
	nada, algo := issues.Query{Text: "no está en ninguno"}, issues.Query{Text: "manzana"}
	res, err := e.svc.List(ctx, e.cp, nada)
	if err != nil || len(res.Items) != 0 || res.Total != 0 || res.Open != 0 || res.Closed != 0 {
		t.Errorf("List: %+v %v", res, err)
	}
	if res, err = e.svc.Search(ctx, []conv.Project{e.cp, ocp}, nada); err != nil || len(res.Items) != 0 || res.Total != 0 {
		t.Errorf("Search: %+v %v", res, err)
	}
	if open, closed, err := e.svc.Counts(ctx, here, nada); err != nil || open+closed != 0 {
		t.Errorf("Counts: %d+%d %v", open, closed, err)
	}
	if found, total, err := e.svc.SearchPage(ctx, here, nada, 0, 20); err != nil || len(found) != 0 || total != 0 {
		t.Errorf("SearchPage: %d de %d, %v", len(found), total, err)
	}
	if found, total, err := e.svc.ProjectPage(ctx, e.cp, nada, 0, 20); err != nil || len(found) != 0 || total != 0 {
		t.Errorf("ProjectPage: %d de %d, %v", len(found), total, err)
	}
	if found, err := e.svc.All(ctx, e.cp, nada, 20); err != nil || len(found) != 0 {
		t.Errorf("All: %d, %v", len(found), err)
	}
	if found, total, err := e.svc.Column(ctx, e.cp, nada, 20); err != nil || len(found) != 0 || total != 0 {
		t.Errorf("Column: %d de %d, %v", len(found), total, err)
	}
	// Los filtros guardados que avisan (jobs) entran por aquí.
	for _, c := range []struct {
		q    issues.Query
		want int
	}{{nada, 0}, {algo, 1}} {
		if found, over, err := issues.Matching(ctx, e.q, e.ana.ID, e.cp, c.q, 20); err != nil || over || len(found) != c.want {
			t.Errorf("Matching %q: %v %v %v", c.q.Text, found, over, err)
		}
	}

	// Varios comentarios en una sentencia, de dos issues.
	exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		SELECT $1, 'issue', k, 'user', 'ana', b FROM (VALUES ('9', 'Pera primera'), ('9', 'kiwi'), ('10', 'pera')) v (k, b)`, e.cp.ID)
	check(here, "pera", 9, 10)
	check(here, "kiwi", 9)
	// Y editados o borrados en una sola sentencia.
	exec(`UPDATE conv_comments SET body = replace(replace(body, 'Pera', 'Mango'), 'pera', 'mango') WHERE project_id = $1`, e.cp.ID)
	check(here, "pera")
	check(here, "mango", 9, 10)
	exec(`DELETE FROM conv_comments WHERE project_id = $1 AND (body ILIKE 'mango%' OR body = 'kiwi')`, e.cp.ID)
	check(here, "mango")
	check(here, "kiwi")

	exec(`DELETE FROM conv_moderation WHERE comment_id = $1`, hidden)
	check(here, "manzana", 1, 3)
	exec(`UPDATE conv_comments SET pending_by = NULL WHERE id = $1`, pending)
	check(here, "manzana", 1, 3, 4)

	if err := e.svc.SetTitle(ctx, e.cp, 7, ana, "Ornitorrinco"); err != nil {
		t.Fatal(err)
	}
	check(here, "ornitorrinco", 7)
	check(here, "tema 7")

	moved, err := e.svc.Transfer(ctx, e.cp, 1, ocp, ana)
	if err != nil {
		t.Fatal(err)
	}
	check(there, "ñandú", moved.Issue.Number)

	// Más de mil coincidencias van por la otra rama de la consulta.
	exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name)
		SELECT $1, 1000 + g, 'montón', 'user', 'ana' FROM generate_series(1, 1100) g`, e.cp.ID)
	if _, total, err := e.svc.SearchPage(ctx, here, issues.Query{Text: "montón"}, 0, 20); err != nil || total != 1100 {
		t.Errorf("montón: total %d, %v", total, err)
	}
	if open, closed, err := e.svc.Counts(ctx, here, issues.Query{Text: "montón"}); err != nil || open != 1100 || closed != 0 {
		t.Errorf("montón cuenta %d+%d: %v", open, closed, err)
	}

	// Con la RLS puesta: el comentario escrito con el rol de la aplicación entra en el texto, y otra organización no lo ve.
	app := dbtest.CloudPool(t, e.pool)
	own, other := rls.WithOrg(ctx, e.cp.OrgID), rls.WithOrg(ctx, uuid.New())
	aq := store.New(app)
	ac := conv.New(app, aq)
	issues.New(app, aq, ac, labels.New(aq, ac)) // registra la conversación de los issues
	if _, err := ac.AddComment(own, issues.Subject(e.cp, 8), beto, conv.CommentInput{Body: "escrito bajo rls"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ctx  context.Context
		want int
	}{{own, 1}, {other, 0}} {
		ids, err := aq.IssuesMatchingText(c.ctx, store.IssuesMatchingTextParams{ProjectIds: []uuid.UUID{e.cp.ID}, Text: "bajo rls"})
		if err != nil || len(ids) != c.want {
			t.Errorf("con RLS: %d issues, quería %d: %v", len(ids), c.want, err)
		}
	}
	textoDeBusquedaAlDia(t, e.pool)
}
