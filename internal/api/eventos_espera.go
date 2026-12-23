package api

// «?wait=N» en GET /user/events y GET …/events: si no hay nada tras el cursor, la petición aguarda hasta que lo haya o venza, y
// contesta como siempre, para que un agente no gaste su cupo preguntando en bucle. Se mira la base cada poco (las señales de la
// capa en vivo son por proyecto y de una sola instancia); entre miradas no queda ninguna conexión tomada ni memoria apartada.
// Al despertar se vuelve a validar el token y los permisos antes de leer.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/tokens"
)

const (
	// maxEventsWait cabe de sobra en el plazo de un GET (readDeadline) y en el minuto que suelen dar los clientes.
	maxEventsWait  = 30 * time.Second
	eventsWaitPace = 2 * time.Second
	// Las esperas a la vez, por cuenta que paga (la persona y sus agentes) y en todo el proceso. Pasado el tope se contesta
	// sin aguardar.
	eventsWaitsPerAccount = 32
	eventsWaitsTotal      = 256
)

// WaitedHeader va en la respuesta que aguardó: lo que tardó no es la demora de una petición lenta.
const WaitedHeader = "Jighub-Waited"

type eventWaits struct {
	mu    sync.Mutex
	by    map[uuid.UUID]int
	total int
}

// enter ocupa un sitio; con ok falso no queda ninguno. leave se llama siempre.
func (g *eventWaits) enter(account uuid.UUID) (leave func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.by[account] >= eventsWaitsPerAccount || g.total >= eventsWaitsTotal {
		return func() {}, false
	}
	if g.by == nil {
		g.by = map[uuid.UUID]int{}
	}
	g.by[account]++
	g.total++
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.by[account]--; g.by[account] <= 0 {
			delete(g.by, account)
		}
		g.total--
	}, true
}

// SetStopping da el contexto que termina cuando el proceso se apaga: las esperas contestan sin agotar su plazo.
func (a *API) SetStopping(ctx context.Context) { a.stopping = ctx }

// waitOf lee «wait» (segundos; más de 30 se queda en 30); con falso ya respondió.
func waitOf(w http.ResponseWriter, r *http.Request) (time.Duration, bool) {
	v := r.URL.Query().Get("wait")
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", "wait son los segundos que se puede aguardar, de 0 a 30.")
		return 0, false
	}
	return time.Duration(min(n, uint64(maxEventsWait/time.Second))) * time.Second, true
}

// eventsWait es la espera de una petición; nil: no se aguarda.
type eventsWait struct {
	until    time.Time
	stopping context.Context
}

// startWait ocupa un sitio para aguardar. No aguarda quien no lo pidió ni quien no lleva token, ni nadie mientras el proceso se
// apaga o hay demasiadas esperas. leave se llama siempre.
func (a *API) startWait(c caller, d time.Duration) (wait *eventsWait, leave func()) {
	stopping := a.stopping
	if stopping == nil {
		stopping = context.Background()
	}
	if d <= 0 || c.token == nil || stopping.Err() != nil {
		return nil, func() {}
	}
	leave, ok := a.waits.enter(c.payer)
	if !ok {
		return nil, leave
	}
	return &eventsWait{until: time.Now().Add(d), stopping: stopping}, leave
}

// nap duerme hasta que pending diga que hay algo, venza el plazo o se apague el proceso; después hay que volver a comprobar
// quién llama y leer. Con falso no hay que leer más: no quedaba plazo o quien preguntaba se fue.
func (e *eventsWait) nap(ctx context.Context, pending func() (bool, error)) bool {
	if e == nil || e.stopping.Err() != nil || !time.Now().Before(e.until) {
		return false
	}
	for {
		t := time.NewTimer(min(time.Until(e.until), eventsWaitPace))
		select {
		case <-ctx.Done():
			t.Stop()
			return false
		case <-e.stopping.Done():
			t.Stop()
			return true
		case <-t.C:
		}
		if !time.Now().Before(e.until) {
			return true
		}
		if more, err := pending(); more || err != nil { // un fallo lo dirá la lectura de verdad
			return true
		}
	}
}

// awake vuelve a comprobar, tras una espera, lo que se miró al entrar y no mira la ruta: el token y el SSO de la organización.
// Con falso ya respondió.
func (a *API) awake(w http.ResponseWriter, r *http.Request, c caller, open bool) (caller, bool) {
	w.Header().Set(WaitedHeader, "1")
	c, err := a.reauth(r, c)
	switch {
	case errors.Is(err, tokens.ErrInvalidToken): // también en pausa: failStale lo distingue
		a.failStale(w, err)
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo validar el token.")
	default:
		return c, a.ssoAllows(w, r, c, open)
	}
	return c, false
}
