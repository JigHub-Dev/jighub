package api

// `If-Match` en PATCH, PUT y DELETE: quien leyó algo y lo va a cambiar manda el `ETag` que le dio el GET de esa misma ruta; si ya
// no es ese, 412 y no se escribe nada. Así dos agentes que editan el mismo issue no se pisan sin enterarse.
//
// Va en la puerta común (need), sin tocar ninguna ruta: la «versión» de algo es lo que el GET contesta hoy a quien pregunta. Los
// que escriben con condición sobre la misma ruta pasan de uno en uno, así que entre comparar y escribir no se cuela otro de ellos.
// Quien escribe sin `If-Match` no espera ni se le frena: la garantía es para quienes la piden, dentro de este proceso.

import (
	"bytes"
	"io"
	"net/http"
	"sync"
)

// condMaxBody es el cuerpo más grande de una escritura con condición: se lee entero antes de tomar el turno.
const condMaxBody = 1 << 20

// pathLocks reparte un turno por ruta y olvida los que nadie usa.
type pathLocks struct {
	mu sync.Mutex
	m  map[string]*pathLock
}

type pathLock struct {
	mu    sync.Mutex
	users int
}

func (l *pathLocks) lock(path string) (unlock func()) {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[string]*pathLock{}
	}
	p := l.m[path]
	if p == nil {
		p = &pathLock{}
		l.m[path] = p
	}
	p.users++
	l.mu.Unlock()
	p.mu.Lock()
	return func() {
		p.mu.Unlock()
		l.mu.Lock()
		if p.users--; p.users == 0 {
			delete(l.m, path)
		}
		l.mu.Unlock()
	}
}

var condLocks pathLocks

// conditional va detrás de las comprobaciones de need y delante de la ruta.
func (a *API) conditional(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		want := r.Header.Get("If-Match")
		if want == "" || (r.Method != http.MethodPatch && r.Method != http.MethodPut && r.Method != http.MethodDelete) {
			h(w, r, c)
			return
		}
		// El cuerpo llega entero antes de tomar el turno: quien escribe despacio no detiene a los demás.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, condMaxBody))
		if err != nil {
			fail(w, http.StatusRequestEntityTooLarge, "too_large", "Con If-Match, el cuerpo admite hasta 1 MiB.")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		defer condLocks.lock(r.URL.EscapedPath())()

		now := a.current(r)
		defer now.release()
		switch now.status {
		case 0, http.StatusOK:
			etag := now.h.Get("ETag")
			switch {
			case etag != "":
			case now.shared != nil: // la respuesta de una petición igual que iba a la vez (freno_codigo.go)
				etag = etagOf(now.shared)
			default:
				etag = etagOf(now.body.Bytes())
			}
			if !etagMatches(want, etag) {
				failDetails(w, http.StatusPreconditionFailed, "precondition_failed",
					"Cambió desde que lo leíste. Vuelve a leerlo y repite con el ETag nuevo. No se escribió nada.", map[string]string{"etag": etag})
				return
			}
		case http.StatusNotFound, http.StatusMethodNotAllowed:
			fail(w, http.StatusPreconditionFailed, "precondition_failed",
				"No hay nada que comparar: esa ruta no tiene un GET tuyo con ETag (o ya no existe). No se escribió nada.")
			return
		default: // quien ahora no puede leerlo (403, 429…) recibe lo que le contestó la lectura
			if wait := now.h.Get("Retry-After"); wait != "" {
				w.Header().Set("Retry-After", wait)
			}
			w.WriteHeader(now.status)
			_, _ = w.Write(now.body.Bytes())
			return
		}
		h(w, r, c)
	}
}

// current es el GET de la misma ruta, sin parámetros, hecho por quien llama y sin mandárselo.
func (a *API) current(r *http.Request) *bufWriter {
	get := r.Clone(r.Context())
	get.Method, get.Body, get.ContentLength = http.MethodGet, http.NoBody, 0
	get.URL.RawQuery = ""
	for _, k := range []string{"If-Match", "If-None-Match", "Content-Type", "Content-Length", "Idempotency-Key"} {
		get.Header.Del(k)
	}
	// Lo que la lectura mandara sin juntar en memoria se descarta.
	b := &bufWriter{w: &errorCapture{header: http.Header{}}, h: http.Header{}}
	a.mux.ServeHTTP(b, get)
	return b
}
