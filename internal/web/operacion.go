package web

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/obs"
	"jighub/internal/salud"
)

// Version la fija main al arrancar (la lee /metrics).
var Version = "dev"

// SetQueueHealth conecta el estado del supervisor de la cola de trabajos (jobs.Supervisor.Up): /listo da 503 mientras la cola esté
// caída o reiniciándose. Sin él (pruebas, instalaciones mínimas) /listo no mira la cola.
func (s *Server) SetQueueHealth(up func() bool) { s.queueUp = up }

// SetQueuePool deja que /metrics cuente también las conexiones de la cola, que tiene su propio pool (db.ForQueue).
func (s *Server) SetQueuePool(p *pgxpool.Pool) { s.queuePool = p }

// SetHealth conecta la vigilancia de la instalación: la enseñan /admin y la API.
func (s *Server) SetHealth(v *salud.Vigia) {
	s.vigia = v
	s.api.SetHealth(v)
}

// vivoPath es la sonda de vida: 200 mientras el proceso atiende peticiones, sin mirar la base, jigd ni el disco, que
// reiniciar jighub no arregla. Cuelga de /salud, que ya es un nombre reservado.
const vivoPath = "/salud/vivo"

func vivo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != vivoPath || r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, "ok\n") // idioma: no, lo lee la sonda
	})
}

// discoEn añade a una sonda cómo está el disco. No cambia el código: reiniciar no libera sitio, y sacar del balanceador a una
// instalación con el disco lleno quitaría también lo que aún funciona (leer, borrar y administrar).
func (s *Server) discoEn(out map[string]any) {
	if s.vigia == nil {
		return
	}
	estado, queHacer := s.vigia.SondaDisco()
	if estado == "" {
		return
	}
	out["disco"] = estado
	if queHacer != "" {
		out["que_hacer"] = queHacer
	}
}

// ready responde /listo: 200 solo si la base contesta, jigd contesta, la cola de trabajos corre y el proceso no se está apagando. Es lo que mira un balanceador o `depends_on`.
// /salud da el mismo estado con más detalle para personas; /listo es la sonda, sin cuerpo útil más allá del código.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	// La versión deja comprobar a quien actualiza que contesta la que acaba de arrancar.
	out := map[string]any{"listo": true, "version": Version}
	code := http.StatusOK
	if s.draining() {
		out["apagando"], out["listo"], code = true, false, http.StatusServiceUnavailable
	}
	if err := s.pool.Ping(ctx); err != nil {
		out["db"], out["listo"], code = "caída", false, http.StatusServiceUnavailable // idioma: no
	}
	if err := s.jd.Call(ctx, "ping", nil, nil); err != nil {
		out["jigd"], out["listo"], code = "caído", false, http.StatusServiceUnavailable // idioma: no
	}
	if s.queueUp != nil && !s.queueUp() {
		out["cola"], out["listo"], code = "caída", false, http.StatusServiceUnavailable // idioma: no
	}
	s.discoEn(out)
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, code, out)
}

// metrics responde /metrics en el formato de texto de Prometheus (ver obs.MetricsAllowed para quién puede leerlo).
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	if !obs.MetricsAllowed(r, strings.TrimSpace(os.Getenv("JIGHUB_METRICS_TOKEN"))) {
		http.NotFound(w, r)
		return
	}
	st := s.pool.Stat()
	extra := []obs.Gauge{
		{Name: "jighub_db_pool_connections", Help: "Conexiones abiertas a PostgreSQL.", Value: float64(st.TotalConns())}, // idioma: no
		{Name: "jighub_db_pool_acquired", Help: "Conexiones de PostgreSQL en uso.", Value: float64(st.AcquiredConns())},  // idioma: no
		{Name: "jighub_db_pool_max", Help: "Máximo de conexiones a PostgreSQL.", Value: float64(st.MaxConns())},          // idioma: no
	}
	if s.queuePool != nil {
		extra = append(extra, obs.Gauge{Name: "jighub_db_queue_connections", Help: "Conexiones abiertas a PostgreSQL por la cola, aparte de jighub_db_pool_connections.", Value: float64(s.queuePool.Stat().TotalConns())}) // idioma: no
	}
	up := 1.0
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.jd.Call(ctx, "ping", nil, nil); err != nil {
		up = 0
	}
	extra = append(extra, obs.Gauge{Name: "jighub_jigd_up", Help: "1 si jigd contesta.", Value: up}) // idioma: no
	if s.vigia != nil {
		extra = append(extra, s.vigia.Gauges(ctx)...)
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	obs.Default.Write(w, Version, extra)
	s.dbMetricsOnce.Do(func() { s.dbMetrics = newDBMetrics(s.pool) })
	s.dbMetrics.WriteMetrics(w)
}
