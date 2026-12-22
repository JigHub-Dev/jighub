package candado

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Lider elige, entre los procesos que comparten la base, el único que hace el trabajo de fondo que no se puede repetir. El que
// llega después espera y toma el relevo en cuanto el anterior suelta el cerrojo (al apagarse) o se cae.
type Lider struct {
	pool   *pgxpool.Pool
	nombre string
	es     atomic.Bool
	c      *Cerrojo // solo lo tocan Intentar (antes de Correr) y Correr

	// Cada es lo que tarda un suplente en volver a intentarlo, y el líder en comprobar que sigue siéndolo.
	Cada time.Duration
}

// NuevoLider prepara la elección con el cerrojo de ese nombre; todavía no intenta tomarlo.
func NuevoLider(pool *pgxpool.Pool, nombre string) *Lider {
	return &Lider{pool: pool, nombre: nombre, Cada: time.Second}
}

// Es dice si este proceso es ahora el líder.
func (l *Lider) Es() bool { return l.es.Load() }

// Intentar prueba una vez. Se llama antes de arrancar los bucles de fondo para que, con un solo proceso, sea líder desde el
// primer paso.
func (l *Lider) Intentar(ctx context.Context) {
	if l.c != nil {
		if l.c.Vivo(ctx) {
			return
		}
		// La conexión murió (reinicio de PostgreSQL): el cerrojo ya no es nuestro.
		l.es.Store(false)
		l.c.Soltar(ctx)
		l.c = nil
		slog.Warn("relevo: se perdió el liderazgo", "cerrojo", l.nombre)
	}
	c, err := Intentar(Fijo(ctx), l.pool, l.nombre)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("relevo: no se pudo pedir el liderazgo", "cerrojo", l.nombre, "error", err)
		}
		return
	}
	if c != nil {
		l.c = c
		l.es.Store(true)
		slog.Info("relevo: este proceso hace el trabajo de fondo", "cerrojo", l.nombre)
	}
}

// Correr mantiene la elección hasta que ctx termina y entonces cede el puesto.
func (l *Lider) Correr(ctx context.Context) {
	defer func() {
		l.es.Store(false)
		l.c.Soltar(context.WithoutCancel(ctx))
		l.c = nil
	}()
	for {
		l.Intentar(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(l.Cada):
		}
	}
}
