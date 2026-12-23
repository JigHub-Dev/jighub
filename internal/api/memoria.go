package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/tope"
)

// Lo que la API aparta en tope.Heavy antes de una lectura grande (como web/memoria.go). La reserva no termina con la ruta: la
// respuesta se arma entera en memoria (bufWriter) y quien la lee despacio la tiene ahí hasta el final, así que se suelta cuando
// termina de escribirse (flush, core.go).
const (
	diffMemory   = 64 << 20 // traer de jig un diff entero, cuyo texto no pasa de 48 MiB; armar la respuesta se suma al saber cuánto es
	listMemory   = 32 << 20 // todos los archivos de un cambio o de un rango sin el texto, o el diff de un archivo
	readMemory   = 16 << 20 // un archivo (2 MiB como mucho), su autoría, una carpeta
	renderMemory = 4 << 20  // pintar el markdown de un README, más 60 veces su texto
)

// Una conversación se lee por páginas (conv.Plan…): se aparta según lo que pesa la página elegida, antes de leer sus textos.
const smallTalk = 1 << 20 // hasta aquí no se aparta: un issue corriente no depende de que haya sitio

// talkPeak es traer unos textos de una conversación y armar la respuesta: cada uno está en la fila, pintado en HTML, codificado
// en JSON (que escapa <, > y &) y en el búfer, y cada fila (comentario, reacción, evento) trae sus estructuras.
func talkPeak(bytes, entries int64) int64 { return 10*bytes + 2<<10*entries }

// talkSized es heavy para una lectura de ese peso; una pequeña no aparta nada.
func (a *API) talkSized(w http.ResponseWriter, r *http.Request, bytes, entries int64) (*http.Request, bool) {
	if peak := talkPeak(bytes, entries); peak > smallTalk {
		return a.heavy(w, r, peak)
	}
	return r, true
}

// talkIfRoom es talkSized sin esperar y sin contestar: para después de una escritura, que no puede acabar en 503. Con falso no
// hay que leer.
func (a *API) talkIfRoom(w http.ResponseWriter, r *http.Request, bytes, entries int64) (*http.Request, bool) {
	peak := min(talkPeak(bytes, entries), tope.Heavy.Max())
	if peak <= smallTalk {
		return r, true
	}
	ctx, release, err := tope.Heavy.TryReserve(r.Context(), peak)
	if err != nil {
		return r, false
	}
	if ctx == r.Context() { // ya iba dentro de una reserva, que no toma nada: la relectura se suma aparte
		release()
		extra, ok := tope.Heavy.TryLend(peak)
		if !ok {
			return r, false
		}
		b := w.(*bufWriter)
		b.extra = append(b.extra, extra)
		b.releases = append(b.releases, func() {}) // send cuenta lo apartado solo si hay algo que soltar
		return r, true
	}
	return hold(w, r, ctx, peak, release), true
}

// diffPeak es armar la respuesta de un diff con ese texto: el texto, el codificador y el búfer.
func diffPeak(d jigd.Diff) int64 {
	var text int64
	for _, f := range d.Files {
		text += int64(len(f.Diff))
	}
	return 8<<20 + 5*text
}

// failMemory contesta que no hubo sitio: 503 con Retry-After, o 413 si no cabrá nunca.
func failMemory(w http.ResponseWriter, err error) {
	var mem *tope.MemoryError
	if !errors.As(err, &mem) { // se acabó el plazo de la petición mientras esperaba sitio
		mem = &tope.MemoryError{}
	}
	mem.SetHeader(w.Header())
	code := "server_busy"
	if mem.TooBig {
		code = "too_large"
	}
	fail(w, mem.Status(), code, mem.UserMessage())
}

// hold deja la reserva a cargo de la respuesta: la suelta quien termine de escribirla. ctx es el que devolvió Reserve; si es el
// mismo de r, la petición ya iba dentro de la reserva de otro (un mensaje grande de /mcp) y esa no se toca.
func hold(w http.ResponseWriter, r *http.Request, ctx context.Context, bytes int64, release func()) *http.Request {
	b := w.(*bufWriter)
	if ctx != r.Context() {
		b.held, b.reserved = ctx, min(bytes, tope.Heavy.Max())
	}
	b.releases = append(b.releases, release)
	return r.WithContext(ctx)
}

// heavy aparta memoria para el resto de la petición, con espera corta. Con falso ya contestó; con true hay que seguir con la
// petición que devuelve.
func (a *API) heavy(w http.ResponseWriter, r *http.Request, bytes int64) (*http.Request, bool) {
	bytes = min(bytes, tope.Heavy.Max()) // una ruta nunca es «demasiado grande»
	// Sin sesión, antes hay turno por dirección (tope.VisitorRead): uno por respuesta, hasta que termina de salir.
	b, turn := w.(*bufWriter), func() {}
	if !b.turn {
		var ok bool
		if turn, ok = tope.VisitorRead(r.Context()); !ok {
			obs.CountRateLimited(obs.LimiterAPI)
			failCap(w, http.StatusTooManyRequests, "rate_limited", fmt.Sprintf("Demasiadas lecturas a la vez desde tu dirección (sin token se atienden %d). Espera 5 s.", tope.VisitorReadsPerOrigin),
				capDetails{Resource: "anonymous_concurrent_reads", Limit: int64(tope.VisitorReadsPerOrigin), RetryAfter: 5})
			return r, false
		}
	}
	ctx, release, err := tope.Heavy.Reserve(r.Context(), bytes)
	if err != nil {
		turn()
		failMemory(w, err)
		return r, false
	}
	b.turn = true
	return hold(w, r, ctx, bytes, func() { release(); turn() }), true
}

// more suma, sin esperar, lo que falte para llegar a total cuando lo ya traído dice que costará más que lo apartado (bytes, lo
// que se le pidió a heavy). Con falso ya contestó.
func (a *API) more(w http.ResponseWriter, total, bytes int64) bool {
	extra := min(total, tope.Heavy.Max()) - min(bytes, tope.Heavy.Max())
	if extra <= 0 {
		return true
	}
	release, ok := tope.Heavy.TryLend(extra)
	if !ok {
		failMemory(w, &tope.MemoryError{})
		return false
	}
	b := w.(*bufWriter)
	b.extra = append(b.extra, release)
	return true
}
