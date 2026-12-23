package issues_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Sustituir el padre de otro proyecto queda anotado en el hijo solo para quien lee ese proyecto, y se avisa a quien seguía al
// padre anterior solo si además puede leer el hijo. Para los demás no hubo nada: ni evento, ni fecha, ni aviso.
func TestReplacedCrossParentHistory(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	bot := conv.User(e.bot.ID, "robot") // hace el cambio: a quien lo hace no se le avisa
	other, ocp := e.second(t)
	child := e.create(t, e.cp, "Hijo")
	oldParent := e.create(t, ocp, "Padre anterior") // ana lo sigue: lo abrió ella
	if err := e.svc.Relate(all, e.cp, child, ana, issues.RelParent, ocp, oldParent); err != nil {
		t.Fatal(err)
	}
	was, err := e.svc.Get(all, e.cp, child)
	if err != nil {
		t.Fatal(err)
	}
	notices := func() (n int, text string) {
		t.Helper()
		err := e.pool.QueryRow(context.Background(), "SELECT count(*), coalesce(string_agg(excerpt, ' '), '') FROM conv_notices WHERE kind = $1 AND recipient_user_id = $2",
			issues.NoticeSubReplaced, e.ana.ID).Scan(&n, &text)
		if err != nil {
			t.Fatal(err)
		}
		return n, text
	}
	// ana no lee el proyecto del hijo: se anota, pero no se le avisa de nada
	e.svc.CanUserRead = func(_ context.Context, _, id uuid.UUID) bool { return id == other.ID }
	before := eventKinds(t, e, child)
	local := e.create(t, e.cp, "Padre nuevo")
	if err := e.svc.SetParent(none, e.cp, child, bot, local); err != nil {
		t.Fatal(err)
	}
	if n, _ := notices(); n != 0 {
		t.Fatalf("sin leer el hijo no hay aviso: %d", n)
	}
	got, err := e.svc.DroppedRelations(all, e.cp, child)
	if err != nil || len(got) != 1 || got[0].Project != "otro" || got[0].Number != oldParent || got[0].Actor != "robot" {
		t.Fatalf("quien lee los dos: %+v %v", got, err)
	}
	if got, err := e.svc.DroppedRelations(none, e.cp, child); err != nil || len(got) != 0 {
		t.Fatalf("sin leer el padre anterior: %+v %v", got, err)
	}
	// en la línea de tiempo común solo queda el padre nuevo, como si no hubiera habido otro
	after := eventKinds(t, e, child)
	if len(after) != len(before)+1 || after[len(after)-1] != "sub_added" {
		t.Fatalf("eventos: %v -> %v", before, after)
	}

	// pudiendo leer los dos, el aviso llega y nombra al hijo
	e.svc.CanUserRead = func(context.Context, uuid.UUID, uuid.UUID) bool { return true }
	second := e.create(t, ocp, "Otro padre")
	if err := e.svc.Relate(all, e.cp, child, bot, issues.RelParent, ocp, oldParent); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, e.cp, child, bot, issues.RelParent, ocp, second); err != nil {
		t.Fatal(err)
	}
	if n, text := notices(); n != 1 || !strings.Contains(text, "jighub#") {
		t.Fatalf("aviso: %d %q", n, text)
	}
	if got, err := e.svc.DroppedRelations(all, e.cp, child); err != nil || len(got) != 2 {
		t.Fatalf("dos sustituciones: %+v %v", got, err)
	}
	// repetir el mismo padre no anota nada
	if err := e.svc.Relate(all, e.cp, child, bot, issues.RelParent, ocp, second); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.DroppedRelations(all, e.cp, child); len(got) != 2 {
		t.Fatalf("repetido: %+v", got)
	}
	if now, err := e.svc.Get(all, e.cp, child); err != nil || now.SubTotal != was.SubTotal {
		t.Fatalf("el hijo: %+v %v", now, err)
	}
}

// Quitar a mano un padre o un bloqueo de otro proyecto queda anotado en el hijo (o en el bloqueado) igual que al sustituirlo:
// solo para quien lee el otro proyecto, y con aviso a quien sigue el otro extremo.
func TestRemovedCrossRelationHistory(t *testing.T) {
	e := setup(t)
	all := conv.WithReadable(context.Background(), readsAll)
	none := conv.WithReadable(context.Background(), readsNone)
	ana := conv.User(e.ana.ID, "ana")
	bot := conv.User(e.bot.ID, "robot")
	_, ocp := e.second(t)
	mine := e.create(t, e.cp, "Hijo y bloqueado")
	parent := e.create(t, ocp, "Padre") // ana sigue los dos: los abrió ella
	blocker := e.create(t, ocp, "Bloqueador")
	e.svc.CanUserRead = func(context.Context, uuid.UUID, uuid.UUID) bool { return true }
	if err := e.svc.Relate(all, e.cp, mine, ana, issues.RelParent, ocp, parent); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, e.cp, mine, ana, issues.RelBlockedBy, ocp, blocker); err != nil {
		t.Fatal(err)
	}
	// desde el otro lado vale igual
	if err := e.svc.Unrelate(all, ocp, parent, bot, issues.RelSubIssue, e.cp, mine); err != nil {
		t.Fatal(err)
	}
	for range 2 { // repetir no anota ni avisa otra vez
		if err := e.svc.Unrelate(all, e.cp, mine, bot, issues.RelBlockedBy, ocp, blocker); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.DroppedRelations(all, e.cp, mine)
	if err != nil || len(got) != 2 || got[0].Block || !got[0].Removed || !got[1].Block || !got[1].Removed || got[1].Number != blocker {
		t.Fatalf("anotado: %+v %v", got, err)
	}
	if got, err := e.svc.DroppedRelations(none, e.cp, mine); err != nil || len(got) != 0 {
		t.Fatalf("sin leer el otro proyecto: %+v %v", got, err)
	}
	for _, kind := range []string{issues.NoticeSubReplaced, issues.NoticeDepRemoved} {
		var n int
		if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM conv_notices WHERE kind = $1 AND recipient_user_id = $2", kind, e.ana.ID).Scan(&n); err != nil || n != 1 {
			t.Fatalf("aviso %s: %d %v", kind, n, err)
		}
	}
}
