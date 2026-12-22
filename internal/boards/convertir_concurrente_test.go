package boards_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"jighub/internal/boards"
	"jighub/internal/store"
)

// Dos réplicas convierten el mismo borrador: las dos lo leen como borrador y solo una abre el issue.
func TestConvertirBorradorALaVezNoDejaUnIssueHuerfano(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	id, err := e.svc.AddDraft(ctx, e.board, "Revisar tiempos de cierre", "mirar el reloj", e.actor)
	if err != nil {
		t.Fatal(err)
	}
	// La fila queda cogida en otra conexión hasta que las dos conversiones hacen cola detrás de ella.
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := store.New(tx).LockBoardItem(ctx, store.LockBoardItemParams{BoardID: e.board.ID, ID: id}); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := e.svc.ConvertDraft(ctx, e.board, id, e.cp, e.actor)
			results <- err
		}()
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int
		err := e.pool.QueryRow(ctx, `WITH RECURSIVE b(pid) AS (SELECT $1::int
			UNION SELECT a.pid FROM pg_stat_activity a JOIN b ON b.pid = ANY(pg_blocking_pids(a.pid)))
			SELECT count(*) - 1 FROM b`, int32(tx.Conn().PgConn().PID())).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 2 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("esperando las dos conversiones en cola, hay %d", waiting)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	won, lost := <-results, <-results
	if won != nil {
		won, lost = lost, won
	}
	if won != nil || !errors.Is(lost, boards.ErrNotDraft) {
		t.Fatalf("una convierte y la otra se entera: %v / %v", won, lost)
	}
	var opened, number int
	err = e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM issues WHERE project_id = $1),
		COALESCE((SELECT last_number FROM project_numbers WHERE project_id = $1), 0)`, e.p1.ID).Scan(&opened, &number)
	if err != nil || opened != 1 || number != 1 {
		t.Fatalf("un issue y un número: %d issues, último número %d (%v)", opened, number, err)
	}
	if d := e.load(t); len(d.Items) != 1 || d.Items[0].Draft {
		t.Errorf("el ítem es el issue: %+v", d.Items)
	}
}

// Editan el borrador mientras se convierte: no sale un issue con el texto viejo, y al reintentar sale con el nuevo.
func TestConvertirBorradorEditadoEntretantoNoUsaElTextoViejo(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	id, err := e.svc.AddDraft(ctx, e.board, "Título viejo", "texto viejo", e.actor)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := store.New(tx).LockBoardItem(ctx, store.LockBoardItemParams{BoardID: e.board.ID, ID: id}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := e.svc.ConvertDraft(ctx, e.board, id, e.cp, e.actor)
		result <- err
	}()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int
		err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`,
			int32(tx.Conn().PgConn().PID())).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("la conversión no llegó a esperar la fila")
		}
	}
	if _, err := store.New(tx).UpdateBoardDraft(ctx, store.UpdateBoardDraftParams{BoardID: e.board.ID, ID: id, Title: "Título nuevo", Body: "texto nuevo"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, boards.ErrDraftChanged) {
		t.Fatalf("convertir con el borrador cambiado: %v", err)
	}
	iss, err := e.svc.ConvertDraft(ctx, e.board, id, e.cp, e.actor)
	if err != nil || iss.Title != "Título nuevo" || iss.Number != 1 {
		t.Fatalf("al reintentar: %+v %v", iss, err)
	}
}
