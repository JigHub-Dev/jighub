package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/tope"
)

// La ruta pesada aparta antes de trabajar, lo suelta al acabar, y lo que ya se pidió no se vuelve a tomar dentro.
func TestHeavyReservesAroundTheHandler(t *testing.T) {
	s := &Server{}
	var nested error
	h := s.heavy(fixed(1<<20), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, release, err := tope.Heavy.Reserve(r.Context(), tope.Heavy.Total()) // dentro no cuenta: ni espera ni se rechaza
		if nested = err; err == nil {
			release()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	for range 3 {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil))
		if w.Code != http.StatusNoContent || nested != nil {
			t.Fatalf("código %d, anidada %v", w.Code, nested)
		}
	}
}

func TestUploadMemoryIsBounded(t *testing.T) {
	for _, n := range []int64{-1, 0, 100 << 20} {
		if got := uploadMemory(n); got < 32<<20 || got > 128<<20 {
			t.Fatalf("%d -> %d", n, got)
		}
	}
}

// Ataque: con los huecos de búsqueda llenos, quien espera uno no tiene memoria apartada.
func TestSearchWaitsWithoutMemory(t *testing.T) {
	as := func() context.Context {
		id := uuid.New()
		return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
	}
	var taken []context.Context
	for range tope.Half() {
		// Puede haber menos huecos que Half: al primero que no queda se deja de pedir, sin aguardar los 10 s de la cola.
		ctx, cancel := context.WithTimeout(as(), 50*time.Millisecond)
		defer cancel()
		c := codesearch.Enter(ctx)
		if codesearch.Refused(c) != nil {
			break
		}
		defer codesearch.Leave(c)
		taken = append(taken, c)
	}
	if len(taken) == 0 {
		t.Fatal("no se pudo tomar ningún hueco de búsqueda")
	}
	used := func() string {
		var b strings.Builder
		tope.Heavy.WriteMetrics(&b)
		_, rest, _ := strings.Cut(b.String(), `used_bytes{part="request"} `)
		line, _, _ := strings.Cut(rest, "\n")
		return line
	}
	before := used()
	during := make(chan string, 1)
	h := (&Server{}).searchGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { during <- used() }))
	served := make(chan struct{})
	go func() {
		defer close(served)
		h(httptest.NewRecorder(), httptest.NewRequestWithContext(as(), http.MethodGet, "/x?modo=texto&q=hola", nil))
	}()
	select {
	case <-served:
		t.Fatal("se atendió sin esperar: quedaban huecos")
	case <-time.After(100 * time.Millisecond):
	}
	if got := used(); got != before {
		t.Fatalf("esperando hueco ya tenía memoria: %s -> %s", before, got)
	}
	codesearch.Leave(taken[0])
	<-served
	if got := <-during; got == before {
		t.Fatalf("al atender no apartó memoria: %s", got)
	}
}

// Con un total corto (hijos del pintor apartados), una ruta que pesa más que la parte de una cuenta se atiende igual, no da 413.
func TestHeavyNeverTooBig(t *testing.T) {
	s := &Server{}
	h := s.heavy(fixed(tope.Heavy.Total()), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("código %d", w.Code)
	}
}
