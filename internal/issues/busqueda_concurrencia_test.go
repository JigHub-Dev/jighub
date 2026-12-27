package issues_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// textoDeBusquedaAlDia falla si issue_search no es justo un título por issue y una fila por comentario a la vista.
func textoDeBusquedaAlDia(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	const sql = `
WITH esperado AS (
    SELECT i.project_id, i.id AS issue_id, NULL::uuid AS comment_id, lower(i.title) AS doc FROM issues i
    UNION ALL
    SELECT i.project_id, i.id, c.id, lower(c.body) FROM conv_comments c
    JOIN issues i ON i.project_id = c.project_id AND i.number::text = c.subject_key
    WHERE c.subject_kind = 'issue' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.body <> ''
      AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
), hay AS (SELECT project_id, issue_id, comment_id, doc FROM issue_search WHERE doc <> '') -- vacía: apartado en cuarentena
SELECT (SELECT count(*) FROM (SELECT * FROM esperado EXCEPT ALL SELECT * FROM hay) f),
       (SELECT count(*) FROM (SELECT * FROM hay EXCEPT ALL SELECT * FROM esperado) s)`
	var faltan, sobran int
	if err := pool.QueryRow(context.Background(), sql).Scan(&faltan, &sobran); err != nil {
		t.Fatal(err)
	}
	if faltan != 0 || sobran != 0 {
		t.Errorf("issue_search: faltan %d filas y sobran %d", faltan, sobran)
	}
}

func numerosCon(t *testing.T, svc *issues.Service, ctx context.Context, p conv.Project, text string) []int {
	t.Helper()
	found, _, err := svc.SearchPage(ctx, []conv.Project{p}, issues.Query{Text: text}, 0, 100)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	got := []int{}
	for _, i := range found {
		got = append(got, i.Number)
	}
	slices.Sort(got)
	return got
}

// Editar un comentario mientras otro lo oculta, lo muestra o lo elimina: no se traban entre sí y no queda buscable lo que ya no
// se ve. Con las sentencias a mano se fuerza cada orden: la primera sin confirmar mientras entra la segunda.
func TestBuscarCambiosCruzados(t *testing.T) {
	e := setup(t)
	ctx := conv.WithReadable(context.Background(), readsAll)
	ana := conv.User(e.ana.ID, "ana")
	e.create(t, e.cp, "tema")

	const (
		editar   = `UPDATE conv_comments SET body = 'pepino editado', rev = rev + 1 WHERE id = $1 AND deleted_at IS NULL`
		eliminar = `UPDATE conv_comments SET deleted_at = now(), body = '' WHERE id = $1`
		ocultar  = `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_name)
			SELECT project_id, subject_kind, subject_key, 'hidden', id, 'spam', 'ana' FROM conv_comments WHERE id = $1`
		mostrar = `DELETE FROM conv_moderation WHERE comment_id = $1`
	)
	nuevo := func() (id string) {
		t.Helper()
		c, err := e.conv.AddComment(ctx, issues.Subject(e.cp, 1), ana, conv.CommentInput{Body: "pepino"})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID.String()
	}
	cruzar := func(antes, primera, segunda string, visible bool) {
		t.Helper()
		id := nuevo()
		if antes != "" {
			if _, err := e.pool.Exec(ctx, antes, id); err != nil {
				t.Fatal(err)
			}
		}
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, primera, id); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := e.pool.Exec(ctx, segunda, id)
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("la segunda no esperó a la primera: %v\n%s\n%s", err, primera, segunda)
		case <-time.After(300 * time.Millisecond):
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("%v\n%s\n%s", err, primera, segunda)
		}
		textoDeBusquedaAlDia(t, e.pool)
		if got := numerosCon(t, e.svc, ctx, e.cp, "pepino"); (len(got) > 0) != visible {
			t.Errorf("visible %v, quería %v:\n%s\n%s", got, visible, primera, segunda)
		}
		if _, err := e.pool.Exec(ctx, "DELETE FROM conv_comments WHERE id = $1", id); err != nil { // con oculto incluido
			t.Fatal(err)
		}
		textoDeBusquedaAlDia(t, e.pool)
	}
	cruzar("", editar, eliminar, false)
	cruzar("", eliminar, editar, false)
	cruzar("", editar, ocultar, false)
	cruzar("", ocultar, editar, false)
	cruzar(ocultar, editar, mostrar, true)
	cruzar(ocultar, mostrar, editar, true)

	// Y por las funciones de la aplicación, muchas veces a la vez.
	for i := range 25 {
		body := "sandía " + strconv.Itoa(i)
		var ids []string
		for range 3 {
			c, err := e.conv.AddComment(ctx, issues.Subject(e.cp, 1), ana, conv.CommentInput{Body: body})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, c.ID.String())
		}
		borrar, ocultado := uuid.MustParse(ids[0]), uuid.MustParse(ids[1])
		done := make(chan error, 4)
		go func() { _, err := e.conv.EditComment(ctx, borrar, ana, body+" editada"); done <- err }()
		go func() { done <- e.conv.DeleteComment(ctx, borrar, ana) }()
		go func() { _, err := e.conv.EditComment(ctx, ocultado, ana, body+" editada"); done <- err }()
		go func() { _, _, err := e.conv.HideComment(ctx, ocultado, ana, "spam"); done <- err }()
		for range 4 {
			// Editar lo que se acaba de eliminar da «no está», por una función o por la base; un interbloqueo no.
			if err := <-done; err != nil && !errors.Is(err, conv.ErrNotFound) && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("vuelta %d: %v", i, err)
			}
		}
	}
	textoDeBusquedaAlDia(t, e.pool)
}

// Tras importar por tandas se encuentran títulos, descripciones y comentarios.
func TestBuscarLoImportadoPorTandas(t *testing.T) {
	e := tandaSetup(t)
	if _, _, err := e.svc.ImportNewBatch(e.ctx, e.cp, tandaInputs()); err != nil {
		t.Fatal(err)
	}
	ctx := conv.WithReadable(e.ctx, readsAll)
	for text, want := range map[string][]int{"issue 2": {2}, "texto 1, ver": {1}, "dos": {1}, "cerrado": {2}} {
		if got := numerosCon(t, e.svc, ctx, e.cp, text); !slices.Equal(got, want) {
			t.Errorf("%q = %v, quería %v", text, got, want)
		}
	}
	textoDeBusquedaAlDia(t, e.admin)
}
