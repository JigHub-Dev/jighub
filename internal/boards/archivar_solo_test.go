package boards_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/boards"
	"jighub/internal/issues"
)

// Archivar solo saca de las vistas lo cerrado hace más de N días, no lo abierto, y no vuelve a sacar al momento lo que se
// rescata (docs/TABLEROS.md, «Archivar solo»).
func TestArchivarSoloLoCerrado(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	b, err := e.svc.SetArchiveAfter(ctx, e.board, 14)
	if err != nil || b.ArchiveAfterDays != 14 {
		t.Fatalf("poner el plazo: %d %v", b.ArchiveAfterDays, err)
	}
	e.board = b
	if _, err := e.svc.SetArchiveAfter(ctx, b, 366); err != boards.ErrArchiveDays {
		t.Fatalf("fuera de rango: %v", err)
	}
	done, open := e.issue(t, e.cp, "Terminado"), e.issue(t, e.cp, "Pendiente")
	item := e.add(t, e.p1, done.Number)
	e.add(t, e.p1, open.Number)
	if err := e.iss.Close(ctx, e.cp, done.Number, e.actor, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	if n := len(e.load(t).Items); n != 2 {
		t.Fatalf("recién cerrado se queda: %d", n)
	}
	later := func(days int) { e.svc.Now = func() time.Time { return time.Now().AddDate(0, 0, days) } }
	later(20)
	if d := e.load(t); len(d.Items) != 1 || d.Items[0].Title != "Pendiente" {
		t.Fatalf("pasado el plazo, solo queda lo abierto: %+v", d.Items)
	}
	// Devuelto a mano: el plazo vuelve a contar desde ahí.
	later(0)
	if err := e.svc.Unarchive(ctx, b, item); err != nil {
		t.Fatal(err)
	}
	later(10)
	if n := len(e.load(t).Items); n != 2 {
		t.Fatalf("rescatado hace diez días: %d", n)
	}
	// Reabierto, no se archiva.
	later(0)
	if err := e.iss.Reopen(ctx, e.cp, done.Number, e.actor); err != nil {
		t.Fatal(err)
	}
	later(40)
	if n := len(e.load(t).Items); n != 2 {
		t.Fatalf("abierto no se archiva: %d", n)
	}
}
