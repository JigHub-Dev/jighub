package tokens_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tokens"
)

// Lo anotado de un secreto visto escrito (token_sightings) se va con el comentario que lo tenía.
func TestAlBorrarElComentarioSeBorraSuHuella(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	secret, _, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.person, Name: "CI", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	comment := func() (id uuid.UUID) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
			VALUES ($1, 'land', '1', 'user', 'ana', $2) RETURNING id`, e.pub.ID, "mira "+secret).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := func(what string, rows, gone int) {
		t.Helper()
		var n, g int
		if err := e.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE gone) FROM token_sightings`).Scan(&n, &g); err != nil {
			t.Fatal(err)
		}
		if n != rows || g != gone {
			t.Fatalf("%s: %d filas y %d marcadas, se esperaban %d y %d", what, n, g, rows, gone)
		}
	}
	sweep := func(notices int) {
		t.Helper()
		if n, err := tokens.SweepSightings(ctx, e.pool); err != nil || n != notices {
			t.Fatalf("pasada: %d %v", n, err)
		}
	}
	const softDelete = `UPDATE conv_comments SET deleted_at = now() WHERE id = $1`

	a, b := comment(), comment()
	sweep(1)
	want("escrito dos veces en el mismo sitio", 1, 0)
	exec(softDelete, a)
	want("queda otro comentario que lo dice", 1, 0)
	exec(softDelete, b)
	want("borrado el último", 0, 0)

	exec(`UPDATE conv_comments SET deleted_at = NULL WHERE id = $1`, b)
	want("recuperado", 1, 0)
	exec(`DELETE FROM conv_comments WHERE id = $1`, b)
	want("borrado del todo antes de mirarlo: falta avisar", 1, 1)
	comment()
	want("vuelto a escribir", 1, 0)
	exec(`DELETE FROM conv_comments`)
	want("y borrado otra vez", 1, 1)
	sweep(1) // se avisa aunque ya no esté
	want("avisado", 0, 0)
}

// Lo visto en el código (ruta del archivo) se va con el proyecto.
func TestAlBorrarElProyectoSeBorraSuHuella(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	secret, _, err := e.tok.Create(ctx, e.caller(e.person), tokens.CreateInput{Owner: e.person, Name: "CI", Permissions: []authz.Action{authz.ProjectRead}})
	if err != nil {
		t.Fatal(err)
	}
	if err := tokens.NotePublished(ctx, e.pool, secret, e.pub.ID, "config/clave.env"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, e.pub.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM token_sightings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("quedan %d: %v", n, err)
	}
}
