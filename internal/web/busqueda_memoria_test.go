package web

// Internas: el peso de una búsqueda frente al reparto (D92) y lo que la página dice de las marcas.

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vcodigo"
)

// Con el reparto corto (150 MiB para las peticiones) caben tres búsquedas a la vez, una de ellas de un visitante; la segunda de
// un visitante no se rechaza de entrada sino que espera, y ninguna es «demasiado grande» ni con el reparto mínimo.
func TestSearchMemoryFitsSmallBudget(t *testing.T) {
	as := func(id uuid.UUID, ip string) context.Context {
		ctx := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
		return tope.WithOrigin(ctx, ip)
	}
	m := tope.NewMemory(200 << 20)
	if m.Max() != 150<<20 {
		t.Fatalf("máximo %d", m.Max())
	}
	var held []func()
	for _, ctx := range []context.Context{as(uuid.New(), "192.0.2.1"), as(uuid.New(), "192.0.2.2"), tope.ForSearch(as(uuid.Nil, "192.0.2.3"))} {
		_, release, err := m.TryReserve(ctx, searchMemory)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, release)
	}
	served := make(chan error, 1)
	go func() {
		_, release, err := m.ReserveWithin(tope.ForSearch(as(uuid.Nil, "192.0.2.4")), searchMemory, codesearch.VisitorWait)
		if err == nil {
			release()
		}
		served <- err
	}()
	held[2]() // el otro visitante termina
	if err := <-served; err != nil {
		t.Errorf("el segundo visitante: %v", err)
	}
	held[0]()
	held[1]()
	for _, total := range []int64{tope.MinTotal, 200 << 20} {
		_, release, err := tope.NewMemory(total).TryReserve(tope.ForSearch(as(uuid.Nil, "192.0.2.5")), searchMemory)
		if err != nil {
			t.Errorf("con %d MiB: %v", total>>20, err)
			continue
		}
		release()
	}
}

// La página dice cuándo en una línea no se marcan todas las coincidencias.
func TestSearchSaysMarksAreCapped(t *testing.T) {
	if got := vcodigo.TextCapped(vcodigo.TextFileVM{}); got != "" {
		t.Errorf("sin recortes dice %q", got)
	}
	if got := vcodigo.TextCapped(vcodigo.TextFileVM{Trimmed: true}); !strings.Contains(got, "32 coincidencias por línea") {
		t.Errorf("con marcas recortadas dice %q", got)
	}
}
