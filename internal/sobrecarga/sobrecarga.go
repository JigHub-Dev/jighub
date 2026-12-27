// Package sobrecarga es el freno común de lo caro de Código (docs/diseno/FRENO-DE-CODIGO.md): cuántas consultas pesadas
// corren a la vez en toda la instalación y por cuenta (los agentes y tokens cuentan en la de su responsable), cuánto puede
// tardar cada una, y una sola ejecución para las peticiones idénticas que llegan juntas.
//
// No sustituye a lo que ya limita cada cosa: la memoria es de tope.Heavy, el hueco y el tiempo de búsqueda son de codesearch,
// las descargas tienen sus puestos y las visitas sin cuenta su turno por dirección. Aquí las visitas solo tienen plazo.
package sobrecarga

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/obs"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

const (
	// RetryAfter es lo que se le dice que espere a quien no cupo.
	RetryAfter = 5 * time.Second
	// MaxShared es lo más que pesa una respuesta que se reparte entre peticiones idénticas; una mayor la arma cada una, con su
	// memoria apartada.
	MaxShared = 2 << 20

	defaultTimeout = 45 * time.Second
	defaultWait    = 10 * time.Second
	// Esperan sitio, como mucho, estas veces lo que corre a la vez: por cuenta y en toda la instalación.
	queuePerAccount = 4
	queueTotal      = 8
)

// ErrTimeout es la causa (context.Cause) del plazo que pone Enter.
var ErrTimeout = errors.New("sobrecarga: la consulta pasó su plazo") // idioma: no: causa interna

// Config son los topes. Un cero deja el valor por omisión.
type Config struct {
	Jobs       int           // a la vez en toda la instalación
	PerAccount int           // a la vez por cuenta
	Timeout    time.Duration // plazo de cada una, contado desde que tiene sitio
	Wait       time.Duration // lo más que hace cola
}

func (c Config) filled() Config {
	if c.Jobs <= 0 {
		c.Jobs = max(2*runtime.GOMAXPROCS(0), 6)
	}
	if c.PerAccount <= 0 {
		c.PerAccount = max(c.Jobs/2, 3)
	}
	c.PerAccount = min(c.PerAccount, c.Jobs)
	if c.Timeout <= 0 {
		c.Timeout = defaultTimeout
	}
	if c.Wait <= 0 {
		c.Wait = defaultWait
	}
	return c
}

// Brake es el freno.
type Brake struct {
	mu      sync.Mutex
	cfg     Config
	pool    *tope.Pool
	waiting int
	by      map[uuid.UUID]int // cuántas de cada cuenta hacen cola
	flights map[string]*flight
	follow  int // cuántas peticiones esperan la respuesta de otra
}

// New arma un freno.
func New(c Config) *Brake {
	b := &Brake{by: map[uuid.UUID]int{}, flights: map[string]*flight{}}
	b.Configure(c)
	return b
}

// Code es el de lo caro de Código: el mismo para la web y la API (y por ella MCP y jh).
var Code = New(Config{})

// Configure fija los topes. Se llama al arrancar, antes de atender.
func (b *Brake) Configure(c Config) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = c.filled()
	b.pool = tope.New(b.cfg.Jobs, b.cfg.PerAccount, b.cfg.Wait)
}

// Limits son los topes que rigen.
func (b *Brake) Limits() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// BusyError es la negativa de Enter.
type BusyError struct {
	Mine  bool // la cuenta ya tiene todas las suyas; si no, está lleno el servidor
	Limit int  // el tope que se alcanzó
}

func (e *BusyError) Error() string { return e.Mensaje(textos.ProyectoBaseBEnEspanol) }

// Mensaje es la negativa en el idioma de ctx.
func (e *BusyError) Mensaje(ctx context.Context) string {
	if e.Mine {
		return textos.ProyectoBaseBCuentaOcupada.T(ctx, e.Limit, tope.Wait(RetryAfter))
	}
	return textos.ProyectoBaseBServidorOcupado.T(ctx, tope.Wait(RetryAfter))
}

// RetryIn hace de BusyError un tope por tiempo (tope.RetryIn).
func (e *BusyError) RetryIn() time.Duration { return RetryAfter }

// TimeoutMessage es lo que se le dice a quien pasó el plazo.
func (b *Brake) TimeoutMessage() string { return b.TimeoutMessageIn(textos.ProyectoBaseBEnEspanol) }

// TimeoutMessageIn es TimeoutMessage en el idioma de ctx.
func (b *Brake) TimeoutMessageIn(ctx context.Context) string {
	return textos.ProyectoBaseBConsultaCortada.T(ctx, tope.Wait(b.Limits().Timeout))
}

// TimedOut dice si ctx venció por el plazo que puso Enter.
func TimedOut(ctx context.Context) bool { return errors.Is(context.Cause(ctx), ErrTimeout) }

type heldKey struct{ b *Brake }

// Enter toma sitio para quien pide (tope.Who) y pone el plazo. release se llama siempre que no haya error (con defer), y da
// igual llamarlo dos veces; suelta el sitio y cancela el contexto devuelto. Con un ctx que ya pasó por aquí no toma nada. Sin
// sitio devuelve *BusyError; si la petición se cancela mientras espera, el error del contexto.
func (b *Brake) Enter(ctx context.Context) (context.Context, func(), error) {
	if ctx.Value(heldKey{b}) != nil {
		return ctx, func() {}, nil
	}
	b.mu.Lock()
	cfg, pool := b.cfg, b.pool
	b.mu.Unlock()
	free := func() {}
	if who, known, anon := tope.Who(ctx); known && !anon {
		release, ok := pool.TryAcquire(ctx)
		if !ok && b.enqueue(who) {
			release, ok = func() (func(), bool) {
				defer b.dequeue(who)
				return pool.Acquire(ctx)
			}()
		}
		if !ok {
			if err := ctx.Err(); err != nil {
				return ctx, nil, err
			}
			obs.CountRateLimited(obs.LimiterCodigo)
			busy := &BusyError{Limit: cfg.Jobs}
			if pool.Held(ctx) >= cfg.PerAccount {
				busy.Mine, busy.Limit = true, cfg.PerAccount
			}
			return ctx, nil, busy
		}
		free = release
	}
	out, cancel := context.WithTimeoutCause(context.WithValue(ctx, heldKey{b}, true), cfg.Timeout, ErrTimeout)
	return out, sync.OnceFunc(func() {
		if TimedOut(out) {
			obs.HeavyTimeouts.Inc()
		}
		cancel()
		free()
	}), nil
}

func (b *Brake) enqueue(who uuid.UUID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting >= queueTotal*b.cfg.Jobs || b.by[who] >= queuePerAccount*b.cfg.PerAccount {
		return false
	}
	b.waiting++
	b.by[who]++
	return true
}

func (b *Brake) dequeue(who uuid.UUID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.waiting--
	if b.by[who]--; b.by[who] <= 0 {
		delete(b.by, who)
	}
}

// Answer es una respuesta 200 que puede valer para otra petición idéntica. Nadie la cambia después de publicarla.
type Answer struct {
	Header http.Header // solo las cabeceras que puso la ruta
	Body   []byte
}

type flight struct {
	done   chan struct{}
	answer *Answer
}

// Following es cuántas peticiones esperan ahora la respuesta de otra idéntica.
func (b *Brake) Following() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.follow
}

// Join junta las peticiones idénticas en marcha. key tiene que identificar la petición ENTERA, credencial incluida: quien
// comparte clave comparte respuesta. A la primera le devuelve publish, que llama exactamente con su respuesta o con nil (con
// defer publish(nil) basta para no dejar a nadie esperando; la segunda llamada no hace nada). Las demás esperan y reciben esa
// respuesta, o ambos nil si no se pudo compartir: entonces hacen su trabajo ellas.
func (b *Brake) Join(ctx context.Context, key string) (answer *Answer, publish func(*Answer), err error) {
	b.mu.Lock()
	if f := b.flights[key]; f != nil {
		b.follow++
		b.mu.Unlock()
		defer func() {
			b.mu.Lock()
			b.follow--
			b.mu.Unlock()
		}()
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
		if f.answer != nil {
			obs.HeavyShared.Inc()
		}
		return f.answer, nil, nil
	}
	f := &flight{done: make(chan struct{})}
	b.flights[key] = f
	b.mu.Unlock()
	var once sync.Once
	return nil, func(a *Answer) {
		once.Do(func() {
			b.mu.Lock()
			delete(b.flights, key)
			b.mu.Unlock()
			f.answer = a
			close(f.done)
		})
	}, nil
}
