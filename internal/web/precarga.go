package web

import (
	"crypto/rand"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"jighub/internal/db"
	"jighub/internal/trafico"
)

// El navegador pide la página al acercar el cursor a un enlace (web/src/js/precarga.js) y la pinta al pulsar. Una precarga
// no es una visita: se sirve sin escribir nada en la base. Las marcas de «visto» se dejan para después (db.Despues): la
// página sale con Jh-Al-Usar y, al usarla, el navegador la pide además con HEAD, que marca como al abrirla. La que quiera
// escribir otra cosa no se entrega (204), así que el clic la pide como siempre. La visita se cuenta cuando el navegador dice
// que la usó.

const (
	cabPrecarga       = "Jh-Precarga"
	cabVisita         = "Jh-Visita"
	cabAlUsar         = "Jh-Al-Usar"
	precargasALaVez   = 4
	precargaTope      = 1 << 20 // de cuerpo ya comprimido: una página mayor no se adelanta
	visitaPendiente   = time.Minute
	visitasPendientes = 512
)

func esPrecarga(r *http.Request) bool { return r.Header.Get(cabPrecarga) != "" }

func (s *Server) precarga(next http.Handler) http.Handler {
	turnos := make(chan struct{}, precargasALaVez)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !esPrecarga(r) {
			next.ServeHTTP(w, r)
			return
		}
		no := func() {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNoContent)
		}
		if r.Method != http.MethodGet || r.Header.Get("HX-Boosted") != "true" || r.Header.Get("Save-Data") == "on" {
			no()
			return
		}
		select {
		case turnos <- struct{}{}:
			defer func() { <-turnos }()
		default:
			no()
			return
		}
		ctx, quisoEscribir := db.SoloLectura(r.Context())
		p := &paginaGuardada{h: http.Header{}}
		next.ServeHTTP(p, r.WithContext(ctx))
		if quisoEscribir() || !p.sirve() {
			no()
			return
		}
		if db.QuedoAlgo(ctx) {
			p.h.Set(cabAlUsar, "1")
		}
		maps.Copy(w.Header(), p.h)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(p.cuerpo)
	})
}

// paginaGuardada retiene la respuesta hasta saber si se puede entregar.
type paginaGuardada struct {
	h      http.Header
	code   int
	cuerpo []byte
	grande bool
}

func (p *paginaGuardada) Header() http.Header { return p.h }

func (p *paginaGuardada) WriteHeader(code int) {
	if p.code == 0 && code >= 200 {
		p.code = code
	}
}

func (p *paginaGuardada) Write(b []byte) (int, error) {
	p.WriteHeader(http.StatusOK)
	if p.grande || len(p.cuerpo)+len(b) > precargaTope {
		p.grande, p.cuerpo = true, nil
		return 0, http.ErrBodyNotAllowed // quien transmite deja de escribir
	}
	p.cuerpo = append(p.cuerpo, b...)
	return len(b), nil
}

// sirve: una página entera, sin nada que el navegador tenga que hacer por sí mismo al recibirla (galletas u órdenes a htmx).
func (p *paginaGuardada) sirve() bool {
	if p.grande || p.code != http.StatusOK || !isPage(p.h) || len(p.h.Values("Set-Cookie")) > 0 {
		return false
	}
	for k := range p.h {
		if strings.HasPrefix(k, "Hx-") {
			return false
		}
	}
	return true
}

// visitas guarda la visita de una página precargada hasta que el navegador dice que la usó.
type visitasPorContar struct {
	mu sync.Mutex
	m  map[string]visitaPorContar
}

type visitaPorContar struct {
	v     trafico.Visit
	hasta time.Time
}

func (c *visitasPorContar) guarda(v trafico.Visit) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if len(c.m) >= visitasPendientes {
		maps.DeleteFunc(c.m, func(_ string, x visitaPorContar) bool { return now.After(x.hasta) })
		if len(c.m) >= visitasPendientes {
			return ""
		}
	}
	if c.m == nil {
		c.m = map[string]visitaPorContar{}
	}
	clave := rand.Text()
	c.m[clave] = visitaPorContar{v: v, hasta: now.Add(visitaPendiente)}
	return clave
}

// toma entrega cada visita una sola vez.
func (c *visitasPorContar) toma(clave string) (trafico.Visit, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	x, ok := c.m[clave]
	delete(c.m, clave)
	return x.v, ok && time.Now().Before(x.hasta)
}

// precargaUsada cuenta la visita de una página que se precargó y se llegó a ver.
func (s *Server) precargaUsada(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256)
	if v, ok := s.visitas.toma(r.PostFormValue("v")); ok && s.traffic != nil {
		s.traffic.Add(v)
	}
	w.WriteHeader(http.StatusNoContent)
}
