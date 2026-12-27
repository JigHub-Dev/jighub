// Package apiusage cuenta las peticiones que hace cada token y cada aplicación autorizada, por día y patrón de ruta, para
// enseñárselo a su dueño (docs/diseno/uso-de-la-api.md). Contar nunca escribe en la base: acumula en memoria y vuelca por
// tandas; y nunca hace fallar ni esperar a una petición.
package apiusage

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/rls"
)

// De qué es una fila: de un token personal o de agente, o de una aplicación autorizada.
const (
	KindToken = "token"
	KindApp   = "app"
)

// Las rutas que no son un patrón de la API.
const (
	RouteMCP      = "POST /mcp"
	RouteExchange = "POST /oauth/token"
	// RouteOther junta lo que no casa con ninguna ruta y lo que pasa del tope de rutas por titular y día.
	RouteOther = "otras"
)

const (
	flushDelay = 30 * time.Second
	flushAt    = 2000  // filas pendientes que adelantan el volcado
	maxPending = 10000 // tope en memoria; lo que no quepa se pierde
	maxRoutes  = 60    // rutas distintas por titular y día
	batchSize  = 1000  // filas por sentencia
)

// Store es lo que el contador necesita de la base (store.Querier lo cumple).
type Store interface {
	AddApiUsage(ctx context.Context, rows []byte) error
	RecordClientVersions(ctx context.Context, rows []byte) error
}

type subject struct {
	kind     string
	id, user uuid.UUID
}

type key struct {
	day string // 2006-01-02, UTC
	subject
	route string
}

type counts struct{ requests, errors, limited int64 }

type row struct {
	Day       string    `json:"day"`
	Kind      string    `json:"kind"`
	SubjectID uuid.UUID `json:"subject_id"`
	UserID    uuid.UUID `json:"user_id"`
	Route     string    `json:"route"`
	Requests  int64     `json:"requests"`
	Errors    int64     `json:"errors"`
	Limited   int64     `json:"limited"`
}

// Recorder acumula las cuentas. Un Recorder nil no cuenta nada.
type Recorder struct {
	db  Store
	now func() time.Time

	mu      sync.Mutex
	pending map[key]*counts
	clients map[clientKey]clientSeen // clientes.go
	day     string
	routes  map[subject]map[string]bool // las distintas de hoy, para el tope
	armed   bool                        // hay un volcado programado
	urgent  bool                        // ya se pidió adelantarlo
	dropped int64

	flushing sync.Mutex // un volcado a la vez
}

// NewRecorder crea el contador sobre la base.
func NewRecorder(db Store) *Recorder {
	return &Recorder{db: db, now: time.Now, pending: map[key]*counts{}, clients: map[clientKey]clientSeen{},
		routes: map[subject]map[string]bool{}}
}

// SetClock cambia el reloj; para las pruebas.
func (r *Recorder) SetClock(now func() time.Time) { r.now = now }

// ---- a quién contar ----

type markKey struct{}

// Mark recoge de quién es la petición en curso.
type Mark struct {
	s       atomic.Pointer[subject]
	renewal atomic.Pointer[uuid.UUID] // clientes.go
}

// Marked deja en el contexto dónde anotar de quién es la petición; lo rellena Identify al autenticar el token.
func Marked(ctx context.Context) (context.Context, *Mark) {
	m := &Mark{}
	return context.WithValue(ctx, markKey{}, m), m
}

// Identify anota de quién es la petición del contexto. Sin Marked no hace nada; vale la primera vez.
func Identify(ctx context.Context, kind string, id, user uuid.UUID) {
	m, ok := ctx.Value(markKey{}).(*Mark)
	if !ok || id == uuid.Nil || user == uuid.Nil {
		return
	}
	m.s.CompareAndSwap(nil, &subject{kind: kind, id: id, user: user})
}

// Done cuenta la petición marcada con la ruta y el estado HTTP con que se contestó. Sin token identificado no cuenta.
func (r *Recorder) Done(m *Mark, route string, status int) {
	if r == nil || m == nil {
		return
	}
	s := m.s.Load()
	if s == nil {
		return
	}
	r.add(*s, route, status)
}

func (r *Recorder) add(s subject, route string, status int) {
	day := r.now().UTC().Format(time.DateOnly)
	r.mu.Lock()
	defer r.mu.Unlock()
	if day != r.day {
		r.day, r.routes = day, map[subject]map[string]bool{}
	}
	seen := r.routes[s]
	if seen == nil {
		if len(r.routes) >= maxPending { // demasiados titulares distintos en un día: se empieza de nuevo la cuenta de rutas
			r.routes = map[subject]map[string]bool{}
		}
		seen = map[string]bool{}
		r.routes[s] = seen
	}
	if !seen[route] && route != RouteOther {
		if len(seen) >= maxRoutes-1 { // una queda para «otras»
			route = RouteOther
		} else {
			seen[route] = true
		}
	}
	k := key{day: day, subject: s, route: route}
	c := r.pending[k]
	if c == nil {
		if len(r.pending) >= maxPending {
			r.dropped++
			return
		}
		c = &counts{}
		r.pending[k] = c
	}
	c.requests++
	switch {
	case status == http.StatusTooManyRequests:
		c.limited++
	case status >= 400:
		c.errors++
	}
	if !r.armed {
		r.armed = true
		time.AfterFunc(flushDelay, r.tick)
	}
	if len(r.pending) >= flushAt && !r.urgent {
		r.urgent = true
		go r.flushLogged()
	}
}

// tick es el volcado programado; si queda algo (llegó mientras volcaba, o falló) programa otro.
func (r *Recorder) tick() {
	r.flushLogged()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) == 0 && len(r.clients) == 0 {
		r.armed = false
		return
	}
	time.AfterFunc(flushDelay, r.tick)
}

func (r *Recorder) flushLogged() {
	defer func() {
		if v := recover(); v != nil {
			slog.Error("uso de la API: pánico al volcar los contadores", "error", v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.Flush(ctx); err != nil {
		slog.Warn("uso de la API: no se pudieron volcar los contadores; se reintenta", "error", err)
	}
}

// Flush escribe lo acumulado. Se llama solo cada tanto y al apagar, ya sin peticiones. Lo que no se pueda escribir vuelve a
// quedar pendiente.
func (r *Recorder) Flush(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.flushing.Lock()
	defer r.flushing.Unlock()
	clientsErr := r.flushClients(ctx)
	r.mu.Lock()
	batch, dropped := r.pending, r.dropped
	r.pending, r.dropped = map[key]*counts{}, 0
	r.mu.Unlock()
	if dropped > 0 {
		slog.Warn("uso de la API: se descartaron cuentas por el tope en memoria", "peticiones", dropped)
	}
	rows := make([]row, 0, len(batch))
	for k, c := range batch {
		rows = append(rows, row{Day: k.day, Kind: k.kind, SubjectID: k.id, UserID: k.user, Route: k.route,
			Requests: c.requests, Errors: c.errors, Limited: c.limited})
	}
	// En el mismo orden en toda instancia: dos que vuelcan a la vez no se bloquean entre sí.
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), slices.Compare(a.SubjectID[:], b.SubjectID[:]),
			slices.Compare(a.UserID[:], b.UserID[:]), cmp.Compare(a.Day, b.Day), cmp.Compare(a.Route, b.Route))
	})
	ctx = rls.Maintenance(ctx, "uso de la API: volcado de los contadores de todos los titulares") // idioma: no
	for start := 0; start < len(rows); start += batchSize {
		raw, err := json.Marshal(rows[start:min(start+batchSize, len(rows))])
		if err == nil {
			err = r.db.AddApiUsage(ctx, raw)
		}
		if err != nil {
			r.restore(rows[start:])
			return err
		}
	}
	r.mu.Lock()
	r.urgent = false
	r.mu.Unlock()
	return clientsErr
}

func (r *Recorder) restore(rows []row) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range rows {
		k := key{day: w.Day, subject: subject{kind: w.Kind, id: w.SubjectID, user: w.UserID}, route: w.Route}
		c := r.pending[k]
		if c == nil {
			if len(r.pending) >= maxPending {
				r.dropped += w.Requests
				continue
			}
			c = &counts{}
			r.pending[k] = c
		}
		c.requests += w.Requests
		c.errors += w.Errors
		c.limited += w.Limited
	}
}

// ---- lo que no es la API ----

// Count envuelve un manejador de una sola ruta (/mcp, /oauth/token): cuenta las peticiones cuyo token llegue a identificarse.
func (r *Recorder) Count(route string, next http.Handler) http.Handler {
	if r == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, mark := Marked(req.Context())
		sw := &statusWriter{ResponseWriter: w}
		finished := false
		defer func() {
			if !finished { // un pánico que contesta quien va por fuera
				sw.status = http.StatusInternalServerError
			}
			r.Done(mark, route, sw.status)
			r.SeeClient(mark, req.UserAgent())
		}()
		next.ServeHTTP(sw, req.WithContext(ctx))
		finished = true
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap deja a http.ResponseController poner plazos en la conexión.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }
