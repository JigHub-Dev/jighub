package web

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"

	"jighub/internal/web/static"
)

// Apagado ordenado. Al actualizar sin cortes el proxy ya apunta a la versión nueva cuando a esta le llega la señal: deja de decirse
// lista, cierra los flujos en vivo pidiendo que se reconecten (llegan a la nueva) y espera lo que estaba haciendo.
type apagado struct {
	once   sync.Once
	ctx    context.Context
	cerrar context.CancelFunc
}

func (a *apagado) contexto() context.Context {
	a.once.Do(func() { a.ctx, a.cerrar = context.WithCancel(context.Background()) })
	return a.ctx
}

// Drain avisa de que este proceso se apaga.
func (s *Server) Drain() {
	s.apagado.contexto()
	s.apagado.cerrar()
}

func (s *Server) draining() bool { return s.apagado.contexto().Err() != nil }

// liveContext es el de la petición de un flujo en vivo: además, termina cuando el proceso se apaga.
func (s *Server) liveContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(s.apagado.contexto(), cancel)
	return ctx, func() { stop(); cancel() }
}

// bye pide al navegador que vuelva pronto, cuando el flujo se cierra porque el proceso se apaga.
func (s *Server) bye(w io.Writer, flush func()) {
	if s.draining() {
		fmt.Fprint(w, "retry: 1000\n\n")
		flush()
	}
}

// Wait espera, hasta que venza ctx, el trabajo que las peticiones dejaron corriendo (subidas a troncos, archivos de versiones,
// intentos de entrada fallidos por anotar) y dice si terminó todo.
func (s *Server) Wait(ctx context.Context) bool {
	done := make(chan struct{})
	go func() {
		s.props.Wait()
		s.rels.Wait()
		s.auth.WaitNotes()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// staticHandler sirve el front de esta versión y, si hay carpeta de datos, también el que quedó de las anteriores, para las
// pestañas abiertas antes de actualizar (static.Conservar).
func (s *Server) staticHandler() http.Handler {
	if s.cfg.DataDir == "" {
		return static.Handler()
	}
	h, err := static.Conservar(filepath.Join(s.cfg.DataDir, "estaticos"))
	if err != nil {
		slog.Warn("estáticos: no se pudieron guardar; las pestañas abiertas antes de actualizar tendrán que recargar", "error", err)
		return static.Handler()
	}
	return h
}
