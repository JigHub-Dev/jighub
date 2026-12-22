package boards_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/boards"
)

// ids de los ítems del tablero en su orden manual.
func (e env) order(t *testing.T) []uuid.UUID {
	t.Helper()
	d := e.load(t)
	out := make([]uuid.UUID, 0, len(d.Items))
	for _, it := range d.Items {
		out = append(out, it.ID)
	}
	return out
}

func sameOrder(t *testing.T, label string, got []uuid.UUID, ids []uuid.UUID, idx ...int) {
	t.Helper()
	if len(got) != len(idx) {
		t.Fatalf("%s: %d ítems, quiero %d", label, len(got), len(idx))
	}
	for i, j := range idx {
		if got[i] != ids[j] {
			t.Fatalf("%s: en la posición %d está el ítem %d, quiero el %d (orden %v)", label, i, indexOf(ids, got[i]), j, got)
		}
	}
}

func indexOf(ids []uuid.UUID, id uuid.UUID) int {
	for i, x := range ids {
		if x == id {
			return i
		}
	}
	return -1
}

func (e env) four(t *testing.T) []uuid.UUID {
	t.Helper()
	var ids []uuid.UUID
	for _, title := range []string{"uno", "dos", "tres", "cuatro"} {
		i := e.issue(t, e.cp, title)
		ids = append(ids, e.add(t, e.p1, i.Number))
	}
	return ids
}

// El orden manual se pide con un ítem ancla, no con un número de posición.
func TestReorderAnchors(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ids := e.four(t)
	sameOrder(t, "al añadir", e.order(t), ids, 0, 1, 2, 3)

	if err := e.svc.Reorder(ctx, e.board, ids[3], ids[0], uuid.Nil); err != nil {
		t.Fatal(err)
	}
	sameOrder(t, "el último antes del primero", e.order(t), ids, 3, 0, 1, 2)

	if err := e.svc.Reorder(ctx, e.board, ids[0], uuid.Nil, ids[2]); err != nil {
		t.Fatal(err)
	}
	sameOrder(t, "el primero después del último", e.order(t), ids, 3, 1, 2, 0)

	if err := e.svc.Reorder(ctx, e.board, ids[1], ids[3], uuid.Nil); err != nil {
		t.Fatal(err)
	}
	sameOrder(t, "antes del primero", e.order(t), ids, 1, 3, 2, 0)

	// Un ancla que ya no existe no rompe el movimiento: se prueba con la otra, y sin ninguna el ítem se queda.
	if err := e.svc.Reorder(ctx, e.board, ids[0], uuid.New(), ids[1]); err != nil {
		t.Fatal(err)
	}
	sameOrder(t, "ancla perdida, la otra vale", e.order(t), ids, 1, 0, 3, 2)
	if err := e.svc.Reorder(ctx, e.board, ids[2], uuid.New(), uuid.New()); err != nil {
		t.Fatal(err)
	}
	sameOrder(t, "sin ancla no cambia nada", e.order(t), ids, 1, 0, 3, 2)

	// Ponerse justo donde ya está no cambia el orden.
	if err := e.svc.Reorder(ctx, e.board, ids[3], ids[2], uuid.Nil); err != nil {
		t.Fatal(err)
	}
	sameOrder(t, "donde ya estaba", e.order(t), ids, 1, 0, 3, 2)

	if err := e.svc.Reorder(ctx, e.board, ids[0], ids[0], uuid.Nil); err != boards.ErrAnchor {
		t.Fatalf("ancla igual al ítem: %v", err)
	}
	if err := e.svc.Reorder(ctx, e.board, uuid.New(), ids[0], uuid.Nil); err != boards.ErrItem {
		t.Fatalf("ítem que no existe: %v", err)
	}
	closed, err := e.svc.SetClosed(ctx, e.board, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Reorder(ctx, closed, ids[0], ids[1], uuid.Nil); err != boards.ErrClosed {
		t.Fatalf("tablero cerrado: %v", err)
	}
}

// Cada movimiento parte la distancia entre dos vecinos por la mitad; al acabarse la precisión se renumera y el orden sigue siendo el pedido.
func TestReorderRebalances(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ids := e.four(t)
	model := append([]uuid.UUID(nil), ids...)
	for n := 0; n < 90; n++ {
		x, y := model[len(model)-1], model[1]
		if err := e.svc.Reorder(ctx, e.board, x, y, uuid.Nil); err != nil {
			t.Fatalf("movimiento %d: %v", n, err)
		}
		rest := model[:len(model)-1]
		model = append([]uuid.UUID{rest[0], x}, rest[1:]...)
	}
	got := e.order(t)
	for i := range model {
		if got[i] != model[i] {
			t.Fatalf("orden tras 90 movimientos: %v, quiero %v", got, model)
		}
	}
	d := e.load(t)
	for i := 1; i < len(d.Items); i++ {
		if !(d.Items[i-1].Position < d.Items[i].Position) {
			t.Fatalf("posiciones repetidas o desordenadas: %v y %v", d.Items[i-1].Position, d.Items[i].Position)
		}
	}
}

// Mover a otra columna y colocar la tarjeta es una sola operación.
func TestPlaceValueAndOrder(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ids := e.four(t)
	f := e.status(t, e.load(t))
	err := e.svc.Place(ctx, e.board, boards.Placement{ItemID: ids[3], SetValue: true, FieldID: f.ID, Value: "En curso", Before: ids[0]}, "ana")
	if err != nil {
		t.Fatal(err)
	}
	d := e.load(t)
	sameOrder(t, "colocado", e.order(t), ids, 3, 0, 1, 2)
	if got := optName(f, d.Items[0]); got != "En curso" {
		t.Fatalf("valor = %q", got)
	}
	// Si el valor es inválido no se mueve nada.
	err = e.svc.Place(ctx, e.board, boards.Placement{ItemID: ids[2], SetValue: true, FieldID: f.ID, Value: "No existe", Before: ids[3]}, "ana")
	if err != boards.ErrOption {
		t.Fatalf("opción inexistente: %v", err)
	}
	sameOrder(t, "sin cambios tras el error", e.order(t), ids, 3, 0, 1, 2)
	// Solo orden: el valor no se toca.
	if err := e.svc.Place(ctx, e.board, boards.Placement{ItemID: ids[3], After: ids[2]}, "ana"); err != nil {
		t.Fatal(err)
	}
	d = e.load(t)
	sameOrder(t, "solo orden", e.order(t), ids, 0, 1, 2, 3)
	if got := optName(f, d.Items[3]); got != "En curso" {
		t.Fatalf("el valor se conserva: %q", got)
	}
}

// Varias personas reordenando a la vez: ningún movimiento falla, no se pierde ni se repite ningún ítem y las posiciones son distintas.
func TestReorderConcurrent(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var ids []uuid.UUID
	for i := 0; i < 8; i++ {
		is := e.issue(t, e.cp, "tarjeta")
		ids = append(ids, e.add(t, e.p1, is.Number))
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	for i := 1; i < len(ids); i++ {
		wg.Add(1)
		go func(x uuid.UUID) {
			defer wg.Done()
			errs <- e.svc.Reorder(ctx, e.board, x, ids[0], uuid.Nil)
		}(ids[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("reordenar a la vez: %v", err)
		}
	}
	d := e.load(t)
	if len(d.Items) != len(ids) {
		t.Fatalf("%d ítems, quiero %d", len(d.Items), len(ids))
	}
	seen := map[uuid.UUID]bool{}
	for i, it := range d.Items {
		if seen[it.ID] {
			t.Fatalf("ítem repetido: %v", it.ID)
		}
		seen[it.ID] = true
		if i > 0 && !(d.Items[i-1].Position < it.Position) {
			t.Fatalf("posiciones repetidas: %v y %v", d.Items[i-1].Position, it.Position)
		}
	}
	// El primero tiene que ser el ítem 0 detrás de los siete que se pusieron antes que él: queda el último de la lista.
	if d.Items[len(d.Items)-1].ID != ids[0] {
		t.Fatalf("el ancla debía quedar al final, está en %d", indexOf(ids, d.Items[len(d.Items)-1].ID))
	}
}
