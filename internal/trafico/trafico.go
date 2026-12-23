// Package trafico cuenta las visitas a las páginas de un proyecto sin guardar quién las hizo.
//
// A la base solo llegan cifras por día: visitas, visitantes únicos, rutas dentro del proyecto y dominios de procedencia. Para
// contar únicos se calcula un HMAC de IP y agente de usuario con una sal aleatoria del día; la sal y las huellas viven solo en
// la memoria del proceso y se tiran al cambiar el día, así que no pasan por la base ni por sus respaldos. A cambio, con varios
// procesos, o tras un reinicio, la misma persona puede contar más de una vez.
package trafico

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

const (
	// Days son los días que se guardan y se enseñan, contando hoy (UTC).
	Days = 14
	// MaxPages y MaxReferrers son los nombres distintos por proyecto y día; lo demás se suma a «otras».
	MaxPages     = 100
	MaxReferrers = 50
	// TopN son las filas que se enseñan de páginas y de procedencias en todo el tramo.
	TopN = 20

	KindPage     = "page"
	KindReferrer = "referrer"

	// Topes de lo que se acumula en memoria entre dos volcados (pendientes y nombres) y en todo el día (huellas).
	maxPending         = 5000
	maxNames           = 20000
	maxVisitorsProject = 20000
	maxVisitors        = 200000
)

// Visit es una visita a una página. IP y Agent solo sirven para la huella del día: no se guardan.
type Visit struct {
	Project  uuid.UUID
	Page     string // ruta dentro del proyecto, sin consulta
	Referrer string // solo el dominio, o vacío
	IP       string
	Agent    string
}

type dayKey struct {
	project uuid.UUID
	day     time.Time
}

type tally struct {
	views, visitors  int64
	pages, referrers map[string]int64
}

// Counter acumula las visitas en memoria hasta el siguiente volcado. Sirve a la vez desde muchas peticiones.
type Counter struct {
	now func() time.Time

	flushing sync.Mutex // un volcado cada vez: el del apagado espera al que ya esté en marcha

	mu         sync.Mutex
	day        time.Time
	salt       [32]byte
	seen       map[[16]byte]struct{}
	perProject map[uuid.UUID]int
	pending    map[dayKey]*tally
	names      int
}

// New crea un contador vacío.
func New() *Counter {
	return &Counter{now: time.Now, pending: map[dayKey]*tally{}}
}

func today(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Since es el primer día que se guarda y se enseña.
func Since(now time.Time) time.Time { return today(now).AddDate(0, 0, 1-Days) }

// rotate tira la sal y las huellas al cambiar el día. Se llama con mu tomado.
func (c *Counter) rotate(day time.Time) {
	if day.Equal(c.day) {
		return
	}
	c.day = day
	_, _ = rand.Read(c.salt[:])
	c.seen, c.perProject = map[[16]byte]struct{}{}, map[uuid.UUID]int{}
}

func (c *Counter) fingerprint(v Visit) (fp [16]byte) {
	mac := hmac.New(sha256.New, c.salt[:])
	mac.Write(v.Project[:]) // la misma persona no se puede relacionar entre proyectos
	_, _ = io.WriteString(mac, v.IP)
	mac.Write([]byte{0})
	_, _ = io.WriteString(mac, v.Agent)
	copy(fp[:], mac.Sum(nil))
	return fp
}

func (c *Counter) count(m map[string]int64, name string, limit int) {
	if _, ok := m[name]; !ok && name != "" {
		if len(m) >= limit || c.names >= maxNames {
			name = ""
		} else {
			c.names++
		}
	}
	m[name]++
}

// Add anota una visita. No toca la base ni espera a nadie.
func (c *Counter) Add(v Visit) {
	c.mu.Lock()
	defer c.mu.Unlock()
	day := today(c.now())
	c.rotate(day)
	key := dayKey{project: v.Project, day: day}
	t := c.pending[key]
	if t == nil {
		if len(c.pending) >= maxPending {
			return
		}
		t = &tally{pages: map[string]int64{}, referrers: map[string]int64{}}
		c.pending[key] = t
	}
	t.views++
	c.count(t.pages, v.Page, MaxPages)
	if v.Referrer != "" {
		c.count(t.referrers, v.Referrer, MaxReferrers)
	}
	fp := c.fingerprint(v)
	if _, ok := c.seen[fp]; !ok && len(c.seen) < maxVisitors && c.perProject[v.Project] < maxVisitorsProject {
		c.seen[fp] = struct{}{}
		c.perProject[v.Project]++
		t.visitors++
	}
}

func (c *Counter) take() map[dayKey]*tally {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rotate(today(c.now())) // aunque no haya visitas, las huellas de ayer se van en el primer volcado de hoy
	out := c.pending
	c.pending, c.names = map[dayKey]*tally{}, 0
	return out
}

// Flush suma a la base lo acumulado. Lo que no se pueda escribir se pierde: reintentar podría contarlo dos veces.
func (c *Counter) Flush(ctx context.Context, q store.Querier) error {
	c.flushing.Lock()
	defer c.flushing.Unlock()
	var first error
	for key, t := range c.take() {
		if ctx.Err() != nil {
			return cmp.Or(first, ctx.Err())
		}
		day := pgtype.Date{Time: key.day, Valid: true}
		if err := q.AddTrafficDay(ctx, store.AddTrafficDayParams{ProjectID: key.project, Day: day, Views: t.views, Visitors: t.visitors}); err != nil {
			first = cmp.Or(first, err)
			continue
		}
		add := func(kind string, names map[string]int64, limit int64) {
			for name, n := range names {
				err := q.AddTrafficItem(ctx, store.AddTrafficItemParams{ProjectID: key.project, Day: day, Kind: kind, Name: name, MaxNames: limit, Views: n})
				first = cmp.Or(first, err)
			}
		}
		add(KindPage, t.pages, MaxPages)
		add(KindReferrer, t.referrers, MaxReferrers)
	}
	return first
}

// Purge borra las cifras de más de Days días.
func Purge(ctx context.Context, q store.Querier, now time.Time) error {
	before := pgtype.Date{Time: Since(now), Valid: true}
	return errors.Join(q.PurgeTrafficDays(ctx, before), q.PurgeTrafficItems(ctx, before))
}
