package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/web"
)

// drenar apaga sin perder nada: la señal ya paró la cola (no toma más trabajos) y los bucles de fondo, y soltó el liderazgo, así
// que la versión nueva toma el relevo mientras esta termina lo que tenía. Se cierran los flujos en vivo y se esperan las
// peticiones, los trabajos y las tareas en segundo plano hasta el plazo. Una segunda señal mata el proceso.
func drenar(stop func(), srv *web.Server, httpSrv *http.Server, queueDone <-chan struct{}, plazo time.Duration, fondo ...<-chan struct{}) {
	stop()
	slog.Info("jighub: apagando", "plazo", plazo.String())
	inicio := time.Now()
	srv.Drain()
	ctx, cancel := context.WithTimeout(context.Background(), plazo)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		slog.Warn("jighub: quedaban peticiones al vencer el plazo; se cortan", "error", err)
		_ = httpSrv.Close()
	}
	if !srv.Wait(ctx) {
		slog.Warn("jighub: quedaban tareas en segundo plano al vencer el plazo; se retoman al volver a pedirlas")
	}
	select {
	case <-queueDone: // el supervisor tiene su propio plazo (el mismo) y después cancela los trabajos, que vuelven a la cola
	case <-time.After(plazo + 15*time.Second - time.Since(inicio)):
		slog.Warn("jighub: la cola no terminó de parar")
	}
	for _, done := range fondo {
		select {
		case <-done:
		case <-time.After(max(time.Second, plazo-time.Since(inicio))):
			slog.Warn("jighub: un bucle de fondo no terminó de parar")
		}
	}
	// Lo que quede contado de los rechazos agrupados, ya sin peticiones ni trabajos y con la base aún abierta. Con plazo propio:
	// el de las peticiones puede haberse gastado entero.
	flush, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	audit.Flush(flush)
	if err := srv.FlushUsage(flush); err != nil {
		slog.Warn("jighub: las últimas cifras de uso de la API no se pudieron guardar", "error", err)
	}
	// Las visitas contadas desde el último volcado (internal/trafico).
	visits, visitsDone := context.WithTimeout(context.Background(), 5*time.Second)
	defer visitsDone()
	srv.FlushTraffic(visits)
	slog.Info("jighub: apagado", "tardó", time.Since(inicio).Round(time.Millisecond).String())
}

// cerrarPool no deja que una tarea que aún sujeta una conexión impida salir.
func cerrarPool(pool *pgxpool.Pool) {
	done := make(chan struct{})
	go func() { pool.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}
