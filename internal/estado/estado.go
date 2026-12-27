// Package estado es lo que enseña la página pública de estado del servicio: si responde cada parte que una persona entiende y
// los incidentes que escribe quien administra la instalación. Nada de lo que sale de aquí lleva versiones, direcciones,
// errores, nombres de máquina, cuentas ni proyectos.
package estado

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Las partes. La clave es la que guarda service_incidents.part; vacía, el incidente no es de una parte concreta.
const (
	PartWeb  = "web"
	PartCode = "codigo"
	PartJobs = "trabajos"
)

// PartKeys son las partes en el orden en que salen.
var PartKeys = []string{PartWeb, PartCode, PartJobs}

// PartName es el nombre de la parte en español, para la API y los avisos.
func PartName(key string) string { return PartLabel(key).En(idioma.ES) }

// PartLabel es el nombre que lee la persona, en los dos idiomas; vacío si la parte no existe.
func PartLabel(key string) idioma.Texto {
	switch key {
	case PartWeb:
		return textos.ProyectoBaseAEstadoWeb
	case PartCode:
		return textos.ProyectoBaseAEstadoCodigo
	case PartJobs:
		return textos.ProyectoBaseAEstadoTrabajos
	}
	return idioma.Texto{}
}

// ValidPart dice si un incidente puede llevar esa parte.
func ValidPart(key string) bool { return key == "" || PartName(key) != "" }

// SettingPublic es el ajuste de la instalación que publica la página ("true" o "false"); sin fila, vale lo que diga el modo.
const SettingPublic = "status_page"

// Topes de lo que se escribe y de lo que se enseña.
const (
	MaxTitle   = 120
	MaxBody    = 2000
	MaxOpen    = 20 // incidentes abiertos a la vez
	MaxUpdates = 50 // textos de un incidente antes de tener que cerrarlo
	// HistoryDays y historyMax acotan el historial de cerrados.
	HistoryDays = 90
	historyMax  = 20
)

// CleanTitle deja un texto plano de una línea: sin caracteres de control ni invisibles (marcas de dirección que disfrazan).
func CleanTitle(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Co):
			return -1
		}
		return r
	}, s)), " ")
}

// CleanBody es CleanTitle línea a línea; las líneas vacías se quitan y cada una sale como un párrafo.
func CleanBody(s string) string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n") {
		if l := CleanTitle(line); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// Update es un texto de un incidente.
type Update struct {
	Body string
	At   time.Time
}

// Incident es un incidente tal como se enseña: sin quién lo escribió.
type Incident struct {
	ID      uuid.UUID
	Title   string
	Part    string
	Opened  time.Time
	Closed  time.Time // cero: sigue abierto
	Updates []Update  // el más nuevo primero
}

// Part es el estado de una parte.
type Part struct {
	Key string
	OK  bool
}

// Snapshot es la foto que ve una visita.
type Snapshot struct {
	Public     bool
	Parts      []Part
	Open, Past []Incident
	Unread     bool // nunca se pudieron leer los incidentes
	At         time.Time
}

// Probes son las comprobaciones de salud, las mismas que usan /salud y /listo.
type Probes struct {
	DB, Code func(context.Context) error
	// Jobs dice si la cola corre; watched en false, este proceso no la vigila y la parte no sale.
	Jobs func() (up, watched bool)
}

const (
	ttl          = 30 * time.Second
	probeTimeout = 2 * time.Second
)

// Board recuerda la foto unos segundos: una visita no cuesta una comprobación ni una consulta.
type Board struct {
	pool          *pgxpool.Pool
	probes        Probes
	defaultPublic bool
	now           func() time.Time

	mu      sync.Mutex
	checked time.Time
	last    Snapshot
	read    bool // last trae el ajuste y los incidentes leídos alguna vez
}

// New arma el tablero; defaultPublic es si la página está publicada cuando nadie lo ha decidido.
func New(pool *pgxpool.Pool, p Probes, defaultPublic bool) *Board {
	return &Board{pool: pool, probes: p, defaultPublic: defaultPublic, now: time.Now}
}

// Invalidate hace que la próxima visita vuelva a mirar (tras un cambio hecho en este proceso).
func (b *Board) Invalidate() {
	b.mu.Lock()
	b.checked = time.Time{}
	b.mu.Unlock()
}

// Snapshot es la foto de, como mucho, hace 30 segundos. Si la base no contesta se conservan el ajuste y los incidentes que ya
// se leyeron.
func (b *Board) Snapshot(ctx context.Context) Snapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if !b.checked.IsZero() && now.Sub(b.checked) < ttl {
		return b.last
	}
	// Quien cierra la pestaña a media comprobación no deja anotado que algo está caído.
	ctx = context.WithoutCancel(ctx)
	next := b.last
	next.At, next.Parts = now, b.check(ctx)
	qctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	public, err := b.Public(qctx)
	var open, past []Incident
	if err == nil {
		open, past, err = b.Incidents(qctx)
	}
	switch {
	case err == nil:
		next.Public, next.Open, next.Past, b.read = public, open, past, true
	default:
		slog.WarnContext(ctx, "estado del servicio: no se pudo leer", "error", err)
		if !b.read {
			next.Public = b.defaultPublic
		}
	}
	next.Unread = !b.read
	b.checked, b.last = now, next
	return next
}

func (b *Board) check(ctx context.Context) []Part {
	ping := func(f func(context.Context) error) <-chan bool {
		ch := make(chan bool, 1)
		go func() {
			c, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			ch <- f(c) == nil
		}()
		return ch
	}
	db, code := ping(b.probes.DB), ping(b.probes.Code)
	parts := []Part{{Key: PartWeb, OK: <-db}, {Key: PartCode, OK: <-code}}
	if b.probes.Jobs != nil {
		if up, watched := b.probes.Jobs(); watched {
			parts = append(parts, Part{Key: PartJobs, OK: up})
		}
	}
	return parts
}

// Public lee si la página está publicada, sin caché.
func (b *Board) Public(ctx context.Context) (bool, error) {
	var v string
	err := b.pool.QueryRow(ctx, `SELECT value FROM instance_settings WHERE key = $1`, SettingPublic).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return b.defaultPublic, nil
	}
	return v == "true", err
}

// Incidents lee los abiertos y los cerrados recientes, sin caché.
func (b *Board) Incidents(ctx context.Context) (open, past []Incident, err error) {
	rows, err := b.pool.Query(ctx, `
		SELECT i.id, i.title, i.part, i.opened_at, i.closed_at, u.body, u.created_at
		FROM (
			(SELECT id, title, part, opened_at, closed_at FROM service_incidents
			 WHERE closed_at IS NULL ORDER BY opened_at DESC LIMIT $1)
			UNION ALL
			(SELECT id, title, part, opened_at, closed_at FROM service_incidents
			 WHERE closed_at >= now() - make_interval(days => $2) ORDER BY closed_at DESC LIMIT $3)
		) i
		JOIN service_incident_updates u ON u.incident_id = i.id
		ORDER BY i.closed_at DESC NULLS FIRST, i.opened_at DESC, i.id, u.id DESC`, MaxOpen, HistoryDays, historyMax)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var in Incident
		var u Update
		var closed *time.Time
		if err := rows.Scan(&in.ID, &in.Title, &in.Part, &in.Opened, &closed, &u.Body, &u.At); err != nil {
			return nil, nil, err
		}
		list := &open
		if closed != nil {
			in.Closed, list = *closed, &past
		}
		if n := len(*list); n == 0 || (*list)[n-1].ID != in.ID {
			*list = append(*list, in)
		}
		last := &(*list)[len(*list)-1]
		last.Updates = append(last.Updates, u)
	}
	return open, past, rows.Err()
}
