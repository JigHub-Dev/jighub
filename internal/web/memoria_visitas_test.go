package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/tope"
)

func visitor(n int) context.Context {
	return authz.WithActor(tope.WithOrigin(context.Background(), "192.0.2."+strconv.Itoa(n)), authz.Anonymous)
}

// Con los turnos de las visitas tomados, otra hace cola y, si no le llega, recibe un 503 que ofrece entrar; con uno libre, busca.
func TestBusquedaSinSesionHaceCola(t *testing.T) {
	defer func(d time.Duration) { codesearch.VisitorWait = d }(codesearch.VisitorWait)
	codesearch.VisitorWait = 20 * time.Millisecond
	var taken []context.Context
	for n := 1; ; n++ {
		c := codesearch.EnterWithin(visitor(n), time.Millisecond)
		defer codesearch.Leave(c)
		if codesearch.Refused(c) != nil {
			break
		}
		taken = append(taken, c)
	}
	if len(taken) == 0 {
		t.Fatal("no cabe ninguna visita")
	}
	ran := false
	h := (&Server{}).searchGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { ran = true }))
	ask := func(query string) *httptest.ResponseRecorder {
		ran = false
		w := httptest.NewRecorder()
		h(w, httptest.NewRequestWithContext(visitor(200), http.MethodGet, "/x?"+query, nil))
		return w
	}
	w := ask("modo=texto&q=hola")
	if ran || w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "Inicia sesión o inténtalo de nuevo") {
		t.Fatalf("sin turno: %d %v %.300s", w.Code, ran, w.Body.String())
	}
	htmx := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(visitor(201), http.MethodGet, "/x?"+query, nil)
		r.Header.Set("HX-Request", "true")
		hw := httptest.NewRecorder()
		h(hw, r)
		return hw
	}
	if hw := htmx("modo=texto&q=hola"); hw.Header().Get("HX-Redirect") == "" {
		t.Fatalf("htmx sin turno sin HX-Redirect: %d %v", hw.Code, hw.Header())
	}
	if hw := htmx("modo=texto&q=hola&parcial=1"); hw.Code != http.StatusOK || hw.Header().Get("HX-Refresh") != "" || !strings.Contains(hw.Body.String(), `hx-get="/x?modo=texto&amp;q=hola&amp;parcial=1"`) {
		t.Fatalf("el sondeo sin turno vuelve a sondear: %d %v %.300s", hw.Code, hw.Header(), hw.Body.String())
	}
	if w := ask("modo=texto&q="); !ran || w.Code != http.StatusOK {
		t.Fatalf("el formulario sin texto no busca y no hace cola: %d %v", w.Code, ran)
	}
	codesearch.VisitorWait = time.Minute
	codesearch.Leave(taken[0])
	if w := ask("modo=texto&q=hola"); !ran || w.Code != http.StatusOK {
		t.Fatalf("con un turno libre: %d %v", w.Code, ran)
	}
}

// Con turno y hueco pero sin memoria: 503, y el turno y el hueco quedan libres para la siguiente.
func TestVisitaSinMemoriaDevuelveTurnoYHueco(t *testing.T) {
	defer func(d time.Duration) { codesearch.VisitorWait = d }(codesearch.VisitorWait)
	codesearch.VisitorWait = 20 * time.Millisecond
	var taken []context.Context
	for n := 1; ; n++ {
		c := codesearch.EnterWithin(visitor(n), time.Millisecond)
		defer codesearch.Leave(c)
		if codesearch.Refused(c) != nil {
			break
		}
		taken = append(taken, c)
	}
	if len(taken) == 0 {
		t.Fatal("no cabe ninguna visita")
	}
	codesearch.Leave(taken[0]) // queda un solo turno: el que la petición tiene que devolver
	_, release, err := tope.Heavy.TryReserve(tope.ForSearch(visitor(150)), tope.Heavy.VisitorSearchRoom())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ran := false
	h := (&Server{}).searchGate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	w := httptest.NewRecorder()
	h(w, httptest.NewRequestWithContext(visitor(151), http.MethodGet, "/x?modo=texto&q=hola", nil))
	if ran || w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("sin memoria: %d %v %v", w.Code, ran, w.Header())
	}
	next := codesearch.EnterWithin(visitor(160), time.Second)
	defer codesearch.Leave(next)
	if err := codesearch.Refused(next); err != nil {
		t.Fatalf("quedó tomado el turno o el hueco: %v", err)
	}
}

// Sin sesión, las lecturas pesadas de una dirección hacen cola; otra dirección pasa, y al quedar un turno libre, ella también.
func TestLecturasPesadasSinSesionPorDireccion(t *testing.T) {
	var held []func()
	for range tope.VisitorReadsPerOrigin {
		release, ok := tope.VisitorRead(visitor(230))
		if !ok {
			t.Fatal("sin turno antes del tope")
		}
		held = append(held, release)
	}
	defer func() {
		for _, f := range held[1:] {
			f()
		}
	}()
	ran := false
	h := (&Server{}).visitorTurn(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ran = true }))
	ask := func(n int) bool {
		ran = false
		ctx, cancel := context.WithTimeout(visitor(n), 20*time.Millisecond)
		defer cancel()
		h(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/x", nil))
		return ran
	}
	if ask(230) {
		t.Fatal("con todos los turnos tomados no debía atender")
	}
	if !ask(231) {
		t.Fatal("otra dirección no hace esa cola")
	}
	held[0]()
	if !ask(230) {
		t.Fatal("con un turno libre debía atender")
	}
}

// Las búsquedas en conversaciones y wikis hacen la misma cola sin sesión; sin texto se atienden sin turno.
func TestBusquedaDeTextoSinSesionHaceCola(t *testing.T) {
	defer func(d time.Duration) { codesearch.VisitorWait = d }(codesearch.VisitorWait)
	codesearch.VisitorWait = 20 * time.Millisecond
	taken := 0
	for n := 1; ; n++ {
		c := codesearch.EnterWithin(visitor(n), time.Millisecond)
		defer codesearch.Leave(c)
		if codesearch.Refused(c) != nil {
			break
		}
		taken++
	}
	if taken == 0 {
		t.Fatal("no cabe ninguna visita")
	}
	ran := false
	h := (&Server{}).textGate(func(http.ResponseWriter, *http.Request) { ran = true })
	ask := func(query string) *httptest.ResponseRecorder {
		ran = false
		w := httptest.NewRecorder()
		h(w, httptest.NewRequestWithContext(visitor(210), http.MethodGet, "/buscar?"+query, nil))
		return w
	}
	if w := ask("q=hola"); ran || w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("sin turno: %d %v %.300s", w.Code, ran, w.Body.String())
	}
	if w := ask("q=+"); !ran || w.Code != http.StatusOK {
		t.Fatalf("sin texto no hace cola: %d %v", w.Code, ran)
	}
}
