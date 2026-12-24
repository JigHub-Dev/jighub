package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"jighub/internal/auth"
)

// A veces el navegador pide dos veces seguidas el retorno de una entrada externa. La ceremonia es de un solo uso, así que la
// segunda enseñaba un error cuando la primera ya estaba abriendo la sesión; y como el navegador descarta la respuesta de la
// primera, ni siquiera tenía la cookie. Se recuerda unos segundos, en memoria, lo que se contestó, y la petición idéntica
// (misma cookie de ceremonia, ruta, parámetros y cuerpo) recibe lo mismo: ni se vuelve a consumir la ceremonia, ni se cambia
// otra vez el código con el proveedor, ni nace otra sesión.
const (
	returnGrace = 5 * time.Second
	returnCap   = 1024
	returnLimit = 30 * time.Second
)

type returnMemory struct {
	mu sync.Mutex
	m  map[[32]byte]*returnFlight
}

type returnFlight struct {
	done   chan struct{}
	status int // 0: no hay respuesta que repetir
	header http.Header
	body   []byte
}

type returnRecorder struct {
	http.ResponseWriter
	status int
	header http.Header
	body   bytes.Buffer
}

func (r *returnRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status, r.header = code, r.ResponseWriter.Header().Clone()
	}
	r.ResponseWriter.WriteHeader(code)
}

// Write guarda la respuesta aunque el navegador ya haya soltado esta conexión: es la que recibirá la petición repetida.
func (r *returnRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	r.body.Write(p)
	_, _ = r.ResponseWriter.Write(p)
	return len(p), nil
}

func (r *returnRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) onceReturn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := s.returnKey(r)
		if !ok {
			h(w, r)
			return
		}
		mem := &s.returns
		mem.mu.Lock()
		f, repeated := mem.m[key]
		if !repeated && len(mem.m) < returnCap {
			if mem.m == nil {
				mem.m = map[[32]byte]*returnFlight{}
			}
			f = &returnFlight{done: make(chan struct{})}
			mem.m[key] = f
		}
		mem.mu.Unlock()
		if f == nil {
			h(w, r)
			return
		}
		if repeated {
			select {
			case <-f.done:
			case <-r.Context().Done():
				return
			}
			if f.status == 0 {
				h(w, r)
				return
			}
			for k, v := range f.header {
				w.Header()[k] = slices.Clone(v)
			}
			w.WriteHeader(f.status)
			_, _ = w.Write(f.body)
			return
		}
		rec := &returnRecorder{ResponseWriter: w}
		// El navegador corta la primera petición al lanzar la segunda: la entrada tiene que terminar igual.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), returnLimit)
		finished := false
		defer func() {
			cancel()
			forget := func() {
				mem.mu.Lock()
				defer mem.mu.Unlock()
				if mem.m[key] == f {
					delete(mem.m, key)
				}
			}
			if finished && rec.status != 0 && rec.status != http.StatusTooManyRequests && rec.status < http.StatusInternalServerError {
				f.status, f.header, f.body = rec.status, rec.header, rec.body.Bytes()
				time.AfterFunc(returnGrace, forget)
			} else {
				forget()
			}
			close(f.done)
		}()
		h(rec, r.WithContext(ctx))
		finished = true
	}
}

// returnKey identifica un retorno. Sin la cookie de la ceremonia no se recuerda nada: quien tenga solo la dirección o la
// respuesta del proveedor no recibe la sesión de nadie.
func (s *Server) returnKey(r *http.Request) ([32]byte, bool) {
	var none [32]byte
	id, err := s.ceremonyID(r)
	if err != nil || r.Method == http.MethodPost && s.crossSite(r) {
		return none, false
	}
	var body []byte
	switch {
	case r.Method != http.MethodPost:
	case r.PostForm != nil:
		body = []byte(r.PostForm.Encode())
	default:
		body, err = io.ReadAll(io.LimitReader(r.Body, maxACSBody+1))
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		if err != nil || len(body) > maxACSBody {
			return none, false
		}
	}
	h := sha256.New()
	for _, part := range [][]byte{[]byte(r.Method), []byte(r.URL.Path), []byte(r.URL.RawQuery), []byte(id.String()), body} {
		sum := sha256.Sum256(part)
		h.Write(sum[:])
	}
	return [32]byte(h.Sum(nil)), true
}

// alreadyIn sirve para el retorno que llega sin ceremonia cuando el navegador ya guardó la sesión de la vuelta anterior: no
// entra a nadie, solo evita el error y sigue a su destino.
func (s *Server) alreadyIn(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := s.currentUser(r); !ok {
		return false
	}
	noStore(w)
	s.auth.SetCookie(w, auth.CeremonyCookie, "", -1)
	http.Redirect(w, r, "/proyectos", http.StatusSeeOther)
	return true
}
