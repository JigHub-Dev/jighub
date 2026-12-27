package jobs

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/backoff"
)

// Runner es lo que el supervisor necesita del cliente de River (lo cumple *river.Client). Es una interfaz pequeña para poder
// probar el supervisor con un doble, sin base de datos.
type Runner interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	StopAndCancel(ctx context.Context) error
	Stopped() <-chan struct{}
}

// SupervisorConfig ajusta el supervisor. Lo que quede en cero toma el valor por omisión que se indica.
type SupervisorConfig struct {
	// Ping comprueba que la base responde (una consulta barata). Obligatorio.
	Ping func(ctx context.Context) error
	// Stalled dice si la cola tiene trabajo disponible que nadie toma (ver StallProbe). Opcional.
	Stalled func(ctx context.Context) (bool, error)
	Log     *slog.Logger

	MinBackoff   time.Duration // 1 s: primera espera tras un fallo
	MaxBackoff   time.Duration // 30 s: tope de la espera
	Heartbeat    time.Duration // 15 s: cada cuánto se pregunta a la base
	PingTimeout  time.Duration // 3 s
	StopTimeout  time.Duration // 10 s: para parar el cliente (primero suave, después cancelando los trabajos)
	DrainTimeout time.Duration // StopTimeout: lo que se espera a los trabajos en curso cuando el proceso se apaga
	StableAfter  time.Duration // 1 min: un cliente que vivió esto o más pone a cero el retroceso
	DownAfter    int           // 2: latidos seguidos sin respuesta para dar la base por caída
	StalledAfter int           // 2: sondas seguidas con la cola atascada para reiniciarla
}

func (c *SupervisorConfig) defaults() {
	if c.Log == nil {
		c.Log = slog.Default().With("componente", "cola")
	}
	set := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	set(&c.MinBackoff, time.Second)
	set(&c.MaxBackoff, 30*time.Second)
	set(&c.Heartbeat, 15*time.Second)
	set(&c.PingTimeout, 3*time.Second)
	set(&c.StopTimeout, 10*time.Second)
	set(&c.StableAfter, time.Minute)
	set(&c.DrainTimeout, c.StopTimeout)
	if c.DownAfter <= 0 {
		c.DownAfter = 2
	}
	if c.StalledAfter <= 0 {
		c.StalledAfter = 2
	}
}

// Supervisor mantiene vivo el cliente de River. River no se recupera solo de todo: si la base se cae o se reinicia (o
// rechaza conexiones con «too many clients») su cliente puede detenerse o quedar sin trabajar sin que el proceso se entere.
// El supervisor:
//
//   - arranca el cliente solo cuando la base responde (con retroceso exponencial, tope y jitter);
//   - vigila Stopped() y un latido a la base: si el cliente se detiene, la base deja de responder `DownAfter` latidos seguidos
//     o la cola tiene trabajo disponible que nadie toma, para el cliente y vuelve a arrancarlo cuando la base responde;
//   - expone su estado: Up (para /listo) y las métricas jighub_river_up y jighub_river_restarts_total.
//
// Se reinicia el mismo cliente (River lo permite: Start tras Stop), así los demás componentes que guardan el *river.Client
// (webhooks, importaciones, rutas web) no quedan con uno viejo.
type Supervisor struct {
	c   Runner
	cfg SupervisorConfig

	up       atomic.Bool
	starts   atomic.Int64
	restarts atomic.Int64
	wait     func(ctx context.Context, d time.Duration) bool // se cambia en las pruebas
}

// NewSupervisor crea el supervisor de c. Run lo hace trabajar.
func NewSupervisor(c Runner, cfg SupervisorConfig) *Supervisor {
	cfg.defaults()
	return &Supervisor{c: c, cfg: cfg, wait: backoff.Sleep}
}

// Up dice si el cliente de River está arrancado y la base respondió en el último latido. /listo devuelve 503 mientras sea falso.
func (s *Supervisor) Up() bool { return s.up.Load() }

// Restarts cuenta los reinicios del cliente (los arranques después del primero).
func (s *Supervisor) Restarts() int64 { return s.restarts.Load() }

// WriteMetrics implementa obs.Collector: jighub_river_up y jighub_river_restarts_total.
func (s *Supervisor) WriteMetrics(w io.Writer) {
	up := 0
	if s.Up() {
		up = 1
	}
	fmt.Fprintf(w, "# HELP jighub_river_up 1 si el cliente de la cola River está arrancado y la base responde.\n# TYPE jighub_river_up gauge\njighub_river_up %d\n", up)                                                                   // idioma: no: métricas y registro
	fmt.Fprintf(w, "# HELP jighub_river_restarts_total Veces que el supervisor reinició la cola River (se detuvo, se atascó o cayó la base).\n# TYPE jighub_river_restarts_total counter\njighub_river_restarts_total %d\n", s.Restarts()) // idioma: no: métricas y registro
}

// Run arranca la cola y la vigila hasta que ctx termina; entonces la para (suave, y cancelando si tarda más de StopTimeout) y
// devuelve. Pensado para correr en su propia goroutine.
func (s *Supervisor) Run(ctx context.Context) {
	log := s.cfg.Log
	runCtx := context.WithoutCancel(ctx) // la parada la decide el supervisor (Stop suave), no la cancelación de ctx
	attempt := 0
	needStop := false // el cliente se arrancó alguna vez y hay que pararlo del todo antes de volver a arrancarlo
	pause := func() bool {
		d := backoff.Delay(attempt, s.cfg.MinBackoff, s.cfg.MaxBackoff)
		attempt++
		return s.wait(ctx, d)
	}
	for ctx.Err() == nil {
		if needStop {
			if !s.stopClient() {
				log.Error("cola: el cliente no termina de parar; se reintenta")
				if !pause() {
					return
				}
				continue
			}
			needStop = false
		}
		if err := s.ping(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Warn("cola: la base no responde; se espera para arrancar", "error", err, "intento", attempt+1)
			if !pause() {
				return
			}
			continue
		}
		if err := s.c.Start(runCtx); err != nil {
			log.Error("cola: no arrancó el cliente de River", "error", err, "intento", attempt+1)
			if !pause() { // un Start fallido deja el cliente parado: no hay nada que parar
				return
			}
			continue
		}
		started := time.Now()
		needStop = true
		if n := s.starts.Add(1); n > 1 {
			s.restarts.Add(1)
			log.Warn("cola: cliente de River reiniciado", "reinicios", s.restarts.Load())
		} else {
			log.Info("cola: cliente de River arrancado")
		}
		s.up.Store(true)
		reason := s.watch(ctx)
		s.up.Store(false)
		if ctx.Err() != nil {
			break
		}
		log.Warn("cola: se reinicia el cliente de River", "motivo", reason, "vivió", time.Since(started).Round(time.Second).String())
		if time.Since(started) >= s.cfg.StableAfter {
			attempt = 0
		}
		if s.stopClient() { // parar ya, sin esperar el retroceso; si no termina, el principio del bucle lo reintenta
			needStop = false
		}
		if !pause() {
			break
		}
	}
	if needStop { // al apagarse el proceso los trabajos en curso tienen más tiempo para terminar
		s.stopClientWithin(s.cfg.DrainTimeout)
	}
}

// watch bloquea mientras el cliente esté sano y devuelve el motivo por el que hay que reiniciarlo ("" si terminó ctx).
func (s *Supervisor) watch(ctx context.Context) string {
	stopped := s.c.Stopped()
	t := time.NewTicker(s.cfg.Heartbeat)
	defer t.Stop()
	dbFails, stalls := 0, 0
	for {
		select {
		case <-ctx.Done():
			return ""
		case <-stopped:
			return "el cliente de River se detuvo solo" // idioma: no: métricas y registro
		case <-t.C:
		}
		if err := s.ping(ctx); err != nil {
			if ctx.Err() != nil {
				return ""
			}
			dbFails++
			s.cfg.Log.Warn("cola: latido sin respuesta de la base", "error", err, "seguidos", dbFails) // idioma: no: métricas y registro
			if dbFails >= s.cfg.DownAfter {
				return "PostgreSQL dejó de responder" // idioma: no: métricas y registro
			}
			continue
		}
		dbFails = 0
		if s.cfg.Stalled == nil {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, s.cfg.PingTimeout)
		stalled, err := s.cfg.Stalled(pctx)
		cancel()
		switch {
		case err != nil:
			s.cfg.Log.Warn("cola: no se pudo medir si la cola está atascada", "error", err) // idioma: no: métricas y registro
		case stalled:
			stalls++
			s.cfg.Log.Warn("cola: hay trabajos disponibles que nadie toma", "seguidos", stalls) // idioma: no: métricas y registro
			if stalls >= s.cfg.StalledAfter {
				return "la cola tiene trabajos disponibles que nadie toma" // idioma: no: métricas y registro
			}
		default:
			stalls = 0
		}
	}
}

func (s *Supervisor) ping(ctx context.Context) error {
	pctx, cancel := context.WithTimeout(ctx, s.cfg.PingTimeout)
	defer cancel()
	return s.cfg.Ping(pctx)
}

// stopClient para el cliente: primero suave y, si no termina, cancelando los trabajos en curso. Devuelve true cuando el cliente
// quedó parado (solo entonces es seguro llamar a Start otra vez: un Start sobre un cliente a medio parar no hace nada).
func (s *Supervisor) stopClient() bool { return s.stopClientWithin(s.cfg.StopTimeout) }

// stopClientWithin es stopClient esperando hasta soft a que los trabajos terminen solos.
func (s *Supervisor) stopClientWithin(soft time.Duration) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			s.cfg.Log.Error("cola: pánico al parar el cliente", "error", fmt.Sprint(r)) // idioma: no: métricas y registro
			ok = false
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), soft)
	err := s.c.Stop(ctx)
	cancel()
	if err != nil {
		ctx, cancel = context.WithTimeout(context.Background(), s.cfg.StopTimeout)
		err = s.c.StopAndCancel(ctx)
		cancel()
	}
	if err != nil {
		return false
	}
	select {
	case <-s.c.Stopped():
		return true
	case <-time.After(s.cfg.StopTimeout):
		return false
	}
}

// StallProbe devuelve la sonda de atasco para SupervisorConfig.Stalled: una cola está atascada si tiene trabajos disponibles
// desde hace más de `after`, no está en pausa y corre menos trabajos de los que cabe (River los toma en menos de un segundo,
// así que esa combinación no ocurre con el cliente sano). Los trabajos «running» más viejos que RunningWindow se ignoran: son
// zombis que dejó una caída de la base (River los rescata al cabo de una hora) y no ocupan un puesto de verdad.
// Una cola ByAttempts aplaza trabajos a propósito y espera con puestos libres: está atascada solo si además no se intentó
// ninguno de los suyos desde hace `after`. Reiniciar River cancela lo que corre en todas las colas.
func StallProbe(pool *pgxpool.Pool, limits []QueueLimit, after time.Duration) func(ctx context.Context) (bool, error) {
	// Una consulta para todas las colas, y solo las que tienen algo esperando: con la cola sana no sale ninguna.
	const q = `SELECT l.cola, e.n,
  (SELECT count(*) FROM river_job WHERE queue = l.cola AND state = 'running' AND attempted_at > now() - make_interval(secs => l.ventana)),
  EXISTS (SELECT 1 FROM river_queue WHERE name = l.cola AND paused_at IS NOT NULL),
  l.intentos AND EXISTS (SELECT 1 FROM river_job WHERE queue = l.cola AND attempted_at > now() - make_interval(secs => $1::float8))
FROM unnest($2::text[], $3::float8[], $4::boolean[]) AS l(cola, ventana, intentos)
CROSS JOIN LATERAL (SELECT count(*) AS n FROM river_job WHERE queue = l.cola AND state = 'available' AND scheduled_at < now() - make_interval(secs => $1::float8)) e
WHERE e.n > 0`
	names, windows, attempts, workers := []string{}, []float64{}, []bool{}, map[string]int{}
	for _, l := range limits {
		names, windows, attempts = append(names, l.Name), append(windows, l.RunningWindow.Seconds()), append(attempts, l.ByAttempts)
		workers[l.Name] = l.MaxWorkers
	}
	return func(ctx context.Context) (bool, error) {
		rows, err := pool.Query(ctx, q, after.Seconds(), names, windows, attempts)
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var waiting, running int64
			var paused, advancing bool
			if err := rows.Scan(&name, &waiting, &running, &paused, &advancing); err != nil {
				return false, err
			}
			if !advancing && stalledQueue(waiting, running, workers[name], paused) {
				return true, nil
			}
		}
		return false, rows.Err()
	}
}

// stalledQueue es la regla de StallProbe sobre los números ya leídos.
func stalledQueue(waiting, running int64, maxWorkers int, paused bool) bool {
	return !paused && waiting > 0 && running < int64(maxWorkers)
}
