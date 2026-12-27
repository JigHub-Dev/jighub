// Package checks guarda los estados que una CI externa (GitHub Actions, un runner propio…) reporta sobre un cambio @N, como
// los «checks» de GitHub pero a la manera de jig: el cambio ya entró al tronco y la CI prueba después. No bloquea nada.
//
// Los nombres que empiezan por OwnPrefix los escribe jighub (los informes de análisis, con ReportAnalysis): la API de CI no los
// admite, y ninguna fuente pisa un check que escribió otra (columna `source`).
//
// Lo que jighub escribe a partir de los informes solo existe para quien ve los resultados (Sight), salvo PublicCoverage: no sale
// en listas, cuentas ni historial de los demás, ni se avisa (ni webhook ni actividad). Toda lectura pide un Sight, y el filtro
// está en las consultas.
//
// Hay una fila por (proyecto, @N, nombre). Reportar otra vez el mismo nombre la actualiza (upsert); cada cambio de estado,
// resumen o enlace queda en el historial. Reportar exactamente lo mismo no escribe ni avisa: una CI que reintenta no genera
// ruido. Guía: docs/API.md, sección «CI externa».
//
// Con el cupo de espacio lleno el estado no se miente: un cambio de estado de un check que ya existe, o un check nuevo en rojo,
// se guardan sin resumen ni enlace; lo demás se rechaza.
//
// Lo guardado está acotado: MaxPerTx nombres por cambio y MaxHistory reportes por nombre. El recorte solo toca el historial:
// el estado vigente (change_checks) no cambia. Lo que ocupa cuenta en el espacio del dueño (columna `bytes`).
package checks

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Estados de un check.
const (
	Pending = "pending"
	Success = "success"
	Failure = "failure"
	Error   = "error"
)

// OwnPrefix es el principio de los nombres de check que escribe jighub.
const OwnPrefix = "jighub/"

// PublicCoverage es el único check de jighub que ve cualquiera que lea el proyecto.
const PublicCoverage = OwnPrefix + "cobertura"

// Sight dice qué checks puede ver quien lee. El valor cero es el de cualquiera: los reservados no existen para él.
type Sight bool

const (
	Anyone   Sight = false
	Insiders Sight = true // quien puede entrar cambios (project.land): ve también los reservados
)

// Fuentes de un check.
const (
	sourceAPI      = "api"
	sourceAnalysis = "analysis"
)

// reserved dice si un nombre es, o se lee como, uno de los de jighub: sin mayúsculas, espacios ni caracteres que no se ven.
func reserved(name string) bool {
	seen := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.In(r, unicode.Cf, unicode.Mn) {
			return -1
		}
		switch r {
		case '\u2044', '\u2215', '\uff0f': // barras que parecen «/»
			return '/'
		}
		return unicode.ToLower(r)
	}, name)
	return strings.HasPrefix(seen, OwnPrefix)
}

// Límites.
const (
	MaxName    = 80
	MaxSummary = 280
	MaxURL     = 500
	MaxPerTx   = 50
	// MaxHistory son los reportes que se guardan de cada check: el vigente y los 20 anteriores. Una pasada de CI deja dos
	// (pending y el resultado), así que caben unas diez repeticiones; con los topes de texto, un cambio lleno no pasa de 2 MB.
	MaxHistory = 21
	// MaxNoticesPerHour son los avisos `check.reported` de un check en una hora cuando solo cambian el resumen o el enlace. Un
	// cambio de estado (y el primer reporte) avisa siempre.
	MaxNoticesPerHour = 20
)

// Recorte: lo que un reporte limpia de paso, y los lotes de Sweep.
const (
	pruneOnReport = 100
	sweepChecks   = 100  // checks por transacción
	sweepRows     = 1000 // filas de historial borradas por transacción
	sweepRounds   = 500  // transacciones por pasada; lo que falte, en la siguiente
)

// rowBytes es lo que se cuenta por fila además de sus textos (el mismo número que la consulta AccountChangeCheck).
const rowBytes = 128

// Errores de validación; las capas de arriba los traducen a respuestas.
var (
	ErrName    = errors.New("el nombre del check debe tener entre 1 y 80 caracteres, sin saltos de línea")                                         // idioma: no
	ErrState   = errors.New("el estado debe ser pending, success, failure o error")                                                                // idioma: no
	ErrSummary = errors.New("el resumen admite hasta 280 caracteres y ningún carácter nulo")                                                       // idioma: no
	ErrURL     = errors.New("el enlace de detalle debe ser https:// con un nombre de sitio, sin usuario ni contraseña, y de hasta 500 caracteres") // idioma: no
	ErrNoLand  = errors.New("ese cambio no existe en el tronco")                                                                                   // idioma: no
	ErrLimit   = errors.New("ese cambio ya tiene demasiados checks (máximo 50)")                                                                   // idioma: no
	// ErrReserved es reportar con un nombre que es de jighub, o que ya escribió otra fuente.
	ErrReserved = errors.New("ese nombre de check está reservado: los que empiezan por «jighub/» los escribe jighub") // idioma: no
)

// IsUserError dice si el error es de validación (la persona puede corregirlo).
func IsUserError(err error) bool {
	for _, e := range []error{ErrName, ErrState, ErrSummary, ErrURL, ErrNoLand, ErrLimit, ErrReserved} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// Check es el estado actual de un check sobre un @N.
type Check struct {
	ID         uuid.UUID
	Tx         uint64
	Name       string
	State      string
	Summary    string
	URL        string
	ReportedBy Actor
	CreatedAt  time.Time
	UpdatedAt  time.Time
	project    uuid.UUID
}

// visto es c como lo lee quien mira en ctx: lo que trae la CI va tapado para quien no es miembro.
func (c Check) visto(ctx context.Context) Check {
	c.Name, c.Summary, c.URL = tapado.Para(ctx, c.project, c.Name), tapado.Para(ctx, c.project, c.Summary), tapado.Para(ctx, c.project, c.URL)
	return c
}

// Actor es quien reporta: una persona o un agente (la cuenta del token de la CI).
type Actor struct {
	Kind string // user | agent
	ID   *uuid.UUID
	Name string
}

// Failing dice si el check cuenta como fallo (failure o error).
func (c Check) Failing() bool { return c.State == Failure || c.State == Error }

// Input es lo que reporta la CI.
type Input struct {
	Name    string
	State   string
	Summary string
	URL     string
}

// Summary cuenta los checks de un cambio. failure incluye los que terminaron en error.
type Summary struct {
	Total   int
	Success int
	Failure int
	Pending int
}

// Entry es una línea del historial de un check.
type Entry struct {
	ID         uuid.UUID
	State      string
	Summary    string
	URL        string
	ReportedBy string
	At         time.Time
}

// ErrCursor es pedir el historial a partir de un reporte que ya no está.
var ErrCursor = errors.New("la lista cambió desde que empezaste a leerla: pídela desde el principio") // idioma: no

// Notifier recibe cada reporte que cambió algo (el puente de webhooks lo implementa).
type Notifier func(ctx context.Context, p store.Project, c Check)

// Service guarda y lee los checks.
type Service struct {
	pool *pgxpool.Pool
	q    store.Querier
	// OnReport, si no es nil, se llama tras guardar un reporte que cambió algo (con el tope de MaxNoticesPerHour).
	OnReport Notifier
	// Room, si no es nil, dice si al dueño de la organización le caben add bytes más (espacio.Fits): *quota.Exceeded si no. Se
	// llama sin ninguna transacción abierta.
	Room func(ctx context.Context, org uuid.UUID, add int64) error
}

// New crea el servicio.
func New(pool *pgxpool.Pool, q store.Querier) *Service { return &Service{pool: pool, q: q} }

func view(r store.ChangeCheck) Check {
	return Check{
		ID: r.ID, Tx: uint64(r.Tx), Name: r.Name, State: r.State, Summary: r.Summary, URL: r.Url,
		ReportedBy: Actor{Kind: r.ReportedByKind, ID: r.ReportedByID, Name: r.ReportedByName},
		CreatedAt:  r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
		project: r.ProjectID,
	}
}

// Clean valida y normaliza lo que reporta la CI.
func Clean(in Input) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	if n := len([]rune(in.Name)); n < 1 || n > MaxName || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 {
		return in, ErrName
	}
	in.State = strings.TrimSpace(in.State)
	switch in.State {
	case Pending, Success, Failure, Error:
	default:
		return in, ErrState
	}
	in.Summary = strings.TrimSpace(in.Summary)
	if len([]rune(in.Summary)) > MaxSummary || strings.ContainsRune(in.Summary, 0) { // PostgreSQL no guarda el nulo
		return in, ErrSummary
	}
	in.URL = strings.TrimSpace(in.URL)
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || len(in.URL) > MaxURL || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(in.URL, " \t\r\n") {
			return in, ErrURL
		}
	}
	return in, nil
}

// Report guarda el estado de un check sobre el cambio tx. Devuelve el check ya guardado y si algo cambió (un reporte idéntico
// al anterior no escribe nada). Es lo que reporta una CI: no puede usar los nombres de jighub.
func (s *Service) Report(ctx context.Context, p store.Project, tx uint64, actor Actor, in Input) (Check, bool, error) {
	in, err := Clean(in)
	if err != nil {
		return Check{}, false, err
	}
	if reserved(in.Name) {
		return Check{}, false, ErrReserved
	}
	return s.report(ctx, p, tx, actor, in, sourceAPI)
}

// ReportAnalysis es Report para lo que jighub calcula de los informes de análisis: el nombre empieza por OwnPrefix. actor es
// quien causó el cálculo. Quien llama comprueba que puede hacerlo.
func (s *Service) ReportAnalysis(ctx context.Context, p store.Project, tx uint64, actor Actor, in Input) (Check, bool, error) {
	in, err := Clean(in)
	if err != nil {
		return Check{}, false, err
	}
	if !strings.HasPrefix(in.Name, OwnPrefix) {
		return Check{}, false, ErrName
	}
	return s.report(ctx, p, tx, actor, in, sourceAnalysis)
}

// Analysis devuelve el check de ese nombre que escribieron los informes de análisis, o ErrNoCheck.
func (s *Service) Analysis(ctx context.Context, projectID uuid.UUID, tx uint64, name string) (Check, error) {
	row, err := s.q.GetChangeCheck(ctx, store.GetChangeCheckParams{ProjectID: projectID, Tx: int64(tx), Name: name, Restricted: true})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.Source != sourceAnalysis {
		return Check{}, ErrNoCheck
	}
	if err != nil {
		return Check{}, err
	}
	return view(row), nil
}

func (s *Service) report(ctx context.Context, p store.Project, tx uint64, actor Actor, in Input, source string) (Check, bool, error) {
	if _, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); errors.Is(err, pgx.ErrNoRows) {
		return Check{}, false, ErrNoLand
	} else if err != nil {
		return Check{}, false, err
	}
	same := func(c store.ChangeCheck) bool {
		return c.State == in.State && c.Summary == in.Summary && c.Url == in.URL
	}
	key := store.GetChangeCheckParams{ProjectID: p.ID, Tx: int64(tx), Name: in.Name, Restricted: true}
	switch cur, err := s.q.GetChangeCheck(ctx, key); {
	case err == nil && cur.Source != source:
		return Check{}, false, ErrReserved
	case err == nil && same(cur): // lo mismo otra vez: ni espacio, ni cerrojo, ni escritura
		return view(cur), false, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return Check{}, false, err
	}
	var noRoom error   // el dueño no tiene sitio: solo se guarda el estado, y solo si callarlo engañaría
	if s.Room != nil { // antes de la transacción: medir usa otra conexión
		add := 2 * (rowBytes + len(in.Name) + len(in.Summary) + len(in.URL) + len(actor.Name))
		var full *quota.Exceeded
		if err := s.Room(ctx, p.OrgID, int64(add)); errors.As(err, &full) {
			noRoom = err
		} else if err != nil {
			return Check{}, false, err
		}
	}
	var out Check
	changed, notify := false, false
	err := func() error {
		t, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = t.Rollback(ctx) }()
		q := store.New(t)
		if err := q.LockChangeChecks(ctx, store.LockChangeChecksParams{ProjectID: p.ID, Tx: int64(tx)}); err != nil {
			return err
		}
		cur, err := q.GetChangeCheck(ctx, key)
		exists := err == nil
		switch {
		case err == nil && cur.Source != source:
			return ErrReserved
		case err == nil:
			if same(cur) {
				out = view(cur)
				return nil
			}
		case errors.Is(err, pgx.ErrNoRows):
			if n, err := q.CountChangeChecks(ctx, store.CountChangeChecksParams{ProjectID: p.ID, Tx: int64(tx)}); err != nil {
				return err
			} else if n >= MaxPerTx && source == sourceAPI { // los de jighub son dos y no los deja fuera una CI
				return ErrLimit
			}
		default:
			return err
		}
		if noRoom != nil {
			switch {
			case exists && cur.State == in.State:
				if cur.Summary == "" && cur.Url == "" { // ya está guardado así: un reintento no es un error
					out = view(cur)
					return nil
				}
				return noRoom
			case !exists && in.State != Failure && in.State != Error:
				return noRoom
			}
			in.Summary, in.URL = "", ""
		}
		row, err := q.UpsertChangeCheck(ctx, store.UpsertChangeCheckParams{
			ProjectID: p.ID, Tx: int64(tx), Name: in.Name, State: in.State, Summary: in.Summary, Url: in.URL,
			ReportedByKind: actor.Kind, ReportedByID: actor.ID, ReportedByName: actor.Name, Source: source,
		})
		if err != nil {
			return err
		}
		if err := q.InsertChangeCheckHistory(ctx, store.InsertChangeCheckHistoryParams{
			CheckID: row.ID, State: row.State, Summary: row.Summary, Url: row.Url, ReportedByName: actor.Name,
		}); err != nil {
			return err
		}
		pruned, err := q.PruneChangeCheckHistory(ctx, store.PruneChangeCheckHistoryParams{CheckID: row.ID, Keep: MaxHistory, Batch: pruneOnReport})
		if err != nil {
			return err
		}
		if pruned < pruneOnReport { // si queda por recortar, lo termina y lo cuenta Sweep
			if err := q.AccountChangeCheck(ctx, store.AccountChangeCheckParams{ID: row.ID, Keep: MaxHistory}); err != nil {
				return err
			}
		}
		notices, err := q.CountCheckNotice(ctx, row.ID)
		if err != nil {
			return err
		}
		notify = !exists || cur.State != row.State || notices <= MaxNoticesPerHour
		out, changed = view(row), true
		return t.Commit(ctx)
	}()
	if err != nil {
		return Check{}, false, err
	}
	// Un check reservado no avisa: el evento llega a la actividad y a webhooks, que leen más personas que quienes lo ven.
	if notify && s.OnReport != nil && (source != sourceAnalysis || out.Name == PublicCoverage) {
		s.OnReport(ctx, p, out)
	}
	return out, changed, nil
}

// ErrNoCheck dice que ese cambio no tiene un check con ese nombre.
var ErrNoCheck = errors.New("ese cambio no tiene un check con ese nombre") // idioma: no

// Get devuelve el check con ese nombre sobre el cambio tx, o ErrNoCheck (también si quien lee no puede verlo).
func (s *Service) Get(ctx context.Context, projectID uuid.UUID, tx uint64, name string, see Sight) (Check, error) {
	// Un nombre que no se pudo guardar no existe (y un byte nulo no llega a la base).
	if len([]rune(name)) > MaxName || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return Check{}, ErrNoCheck
	}
	row, err := s.q.GetChangeCheck(ctx, store.GetChangeCheckParams{ProjectID: projectID, Tx: int64(tx), Name: name, Restricted: bool(see)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Check{}, ErrNoCheck
	}
	if err != nil {
		return Check{}, err
	}
	return view(row).visto(ctx), nil
}

// List devuelve los checks de un cambio que quien lee puede ver, por nombre.
func (s *Service) List(ctx context.Context, projectID uuid.UUID, tx uint64, see Sight) ([]Check, error) {
	rows, err := s.q.ListChangeChecks(ctx, store.ListChangeChecksParams{ProjectID: projectID, Tx: int64(tx), Restricted: bool(see)})
	if err != nil {
		return nil, err
	}
	out := make([]Check, len(rows))
	for i, r := range rows {
		out[i] = view(r).visto(ctx)
	}
	return out, nil
}

// Summaries cuenta los checks de varios cambios que quien lee puede ver, en una sola consulta; los cambios sin ellos no
// aparecen.
func (s *Service) Summaries(ctx context.Context, projectID uuid.UUID, txs []uint64, see Sight) (map[uint64]Summary, error) {
	ids := make([]int64, len(txs))
	for i, t := range txs {
		ids[i] = int64(t)
	}
	rows, err := s.q.ChangeCheckSummaries(ctx, store.ChangeCheckSummariesParams{ProjectID: projectID, Txs: ids, Restricted: bool(see)})
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]Summary, len(rows))
	for _, r := range rows {
		out[uint64(r.Tx)] = Summary{Total: int(r.Total), Success: int(r.Success), Failure: int(r.Failure), Pending: int(r.Pending)}
	}
	return out, nil
}

// History devuelve hasta limit reportes de un check, del primero al último, entre los MaxHistory más recientes. Con after,
// los posteriores a ese reporte; ErrCursor si ya no está.
func (s *Service) History(ctx context.Context, c Check, after *uuid.UUID, limit int) ([]Entry, error) {
	arg := store.ListChangeCheckHistoryParams{CheckID: c.ID, Keep: MaxHistory, Page: int32(min(limit, MaxHistory)),
		AfterAt: pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}}
	if after != nil {
		last, err := s.q.GetChangeCheckHistoryEntry(ctx, store.GetChangeCheckHistoryEntryParams{CheckID: c.ID, ID: *after})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCursor
		}
		if err != nil {
			return nil, err
		}
		arg.AfterAt, arg.AfterID = last.ReportedAt, last.ID
	}
	rows, err := s.q.ListChangeCheckHistory(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{ID: r.ID, State: r.State, Summary: tapado.Para(ctx, c.project, r.Summary), URL: tapado.Para(ctx, c.project, r.Url),
			ReportedBy: r.ReportedByName, At: r.ReportedAt.Time}
	}
	return out, nil
}

// Sweep recorta y cuenta, por lotes, los checks guardados antes del tope (`bytes` = 0): cada transacción toma unos pocos y borra
// como mucho sweepRows filas. Devuelve las filas borradas. Cuando no queda nada, es una consulta.
func (s *Service) Sweep(ctx context.Context) (int64, error) {
	ctx = rls.Maintenance(ctx, "checks: recorte del historial anterior al tope, de todas las organizaciones") // idioma: no
	var total int64
	for range sweepRounds {
		seen, deleted, err := s.sweepBatch(ctx)
		total += deleted
		if err != nil || seen == 0 {
			return total, err
		}
	}
	return total, nil
}

func (s *Service) sweepBatch(ctx context.Context) (seen int, deleted int64, err error) {
	t, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = t.Rollback(ctx) }()
	q := store.New(t)
	ids, err := q.ListUnaccountedChecks(ctx, sweepChecks)
	if err != nil {
		return 0, 0, err
	}
	left := int64(sweepRows)
	for _, id := range ids {
		n, err := q.PruneChangeCheckHistory(ctx, store.PruneChangeCheckHistoryParams{CheckID: id, Keep: MaxHistory, Batch: int32(left)})
		if err != nil {
			return 0, 0, err
		}
		deleted += n
		if n == left { // puede quedar más: sigue en la próxima transacción
			break
		}
		left -= n
		if err := q.AccountChangeCheck(ctx, store.AccountChangeCheckParams{ID: id, Keep: MaxHistory}); err != nil {
			return 0, 0, err
		}
	}
	return len(ids), deleted, t.Commit(ctx)
}
