// Package boards son los Tableros de planificación de jighub: el nivel por encima de la lista y el tablero simple de issues.
// Un tablero es de una organización y reúne issues de cualquiera de sus proyectos de jig (o ítems borrador), con campos
// propios (texto, número, fecha, selección, iteración), vistas guardadas (tabla, tablero, hoja de ruta) y una automatización
// mínima. El estado de un issue nunca se copia: cada ítem lo lee vivo de `issues`. Guía: docs/TABLEROS.md.
//
// El paquete no decide permisos de lectura de los issues: la capa web y la API pasan qué proyectos puede leer quien mira
// (Access) y aquí se descarta lo demás.
package boards

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/politica"
	"jighub/internal/store"
)

// Errores que las capas de arriba traducen a respuestas.
var (
	ErrNotFound     = errors.New("ese tablero no existe")
	ErrTitle        = errors.New("el título del tablero debe tener entre 1 y 80 caracteres")
	ErrVisibility   = errors.New("visibilidad desconocida: private, internal o public")
	ErrPrivateOrg   = errors.New("esta organización es privada: no puede tener tableros públicos")
	ErrClosed       = errors.New("el tablero está cerrado: reábrelo para cambiarlo")
	ErrAboveCap     = errors.New("esta instalación no admite tableros con esa visibilidad")
	ErrItem         = errors.New("ese ítem no existe en el tablero (vale su id o, si es un issue sin archivar, proyecto#12)")
	ErrIssue        = errors.New("no encontré ese issue")
	ErrAlready      = errors.New("ese issue ya está en el tablero")
	ErrDraftTitle   = errors.New("el título del borrador debe tener entre 1 y 200 caracteres")
	ErrNotDraft     = errors.New("ese ítem ya es un issue")
	ErrDraftChanged = errors.New("el borrador cambió mientras se convertía: revísalo y vuelve a intentarlo")
	ErrField        = errors.New("ese campo no existe")
	ErrFieldName    = errors.New("el nombre del campo debe tener entre 1 y 40 caracteres y no puede llevar comillas ni dos puntos")
	ErrFieldTaken   = errors.New("ya hay un campo con ese nombre")
	ErrFieldKind    = errors.New("tipo de campo desconocido: text, number, date, select o iteration")
	ErrOption       = errors.New("esa opción no existe en el campo")
	ErrOptionName   = errors.New("el nombre de la opción debe tener entre 1 y 40 caracteres")
	ErrOptionTaken  = errors.New("ya hay una opción con ese nombre en el campo")
	ErrColor        = errors.New("el color son seis cifras hexadecimales, por ejemplo 2f6fed")
	ErrIteration    = errors.New("esa iteración no existe")
	ErrIterDays     = errors.New("la duración de una iteración va de 1 a 90 días")
	ErrDate         = errors.New("la fecha se escribe AAAA-MM-DD")
	ErrNumber       = errors.New("escribe un número, por ejemplo 3 o 2,5")
	ErrValue        = errors.New("ese valor no sirve para este campo")
	ErrView         = errors.New("esa vista no existe")
	ErrLastView     = errors.New("el tablero necesita al menos una vista")
	ErrViewName     = errors.New("el nombre de la vista debe tener entre 1 y 40 caracteres")
	ErrMyViewLimit  = errors.New("llegaste al máximo de vistas propias (" + strconv.Itoa(MaxMyViews) + " por tablero y " + strconv.Itoa(MaxMyViewsOrg) + " en la organización): borra alguna")
	ErrViewTooBig   = errors.New("la vista guarda demasiado: acorta el filtro o elige menos columnas")
	ErrLayout       = errors.New("tipo de vista desconocido: table, board o roadmap")
	ErrRule         = errors.New("esa regla necesita un campo de selección y una de sus opciones")
	ErrTrigger      = errors.New("evento desconocido: added, closed, reopened o assigned")
	ErrAnchor       = errors.New("no pude colocar el ítem junto a ese otro; recarga el tablero")
	ErrScale        = errors.New("escala desconocida: weeks o months")
)

// Servicio de tableros.
type Service struct {
	pool   *pgxpool.Pool
	q      store.Querier
	issues *issues.Service
	labels *labels.Service
	// Now es el reloj (las pruebas lo cambian).
	Now func() time.Time
	// Conv aplica a los borradores los topes de texto de la conversación. Nil: sin topes.
	Conv *conv.Service
}

// charge cuenta un borrador. Un tablero es de la organización y no de un proyecto: solo cuenta contra la cuenta.
func (s *Service) charge(ctx context.Context, q *store.Queries, actor conv.Actor, bytes int) error {
	if s.Conv == nil {
		return nil
	}
	return s.Conv.ChargeIn(ctx, q, actor, uuid.Nil, conv.WriteComment, bytes)
}

// New crea el servicio. Quien lo conecta al servicio de issues llama también a Hook para la automatización.
func New(pool *pgxpool.Pool, q store.Querier, iss *issues.Service, lab *labels.Service) *Service {
	return &Service{pool: pool, q: q, issues: iss, labels: lab, Now: time.Now}
}

// Hook engancha la automatización al servicio de issues: cuando un issue se cierra o se reabre (a mano o por un land en
// @verde) o se asigna, sus ítems aplican las reglas de su tablero.
func (s *Service) Hook() {
	s.issues.OnState = func(ctx context.Context, projectID uuid.UUID, number int, state string) {
		if err := s.OnIssueState(ctx, projectID, number, state); err != nil {
			slog.WarnContext(ctx, "tableros: no se aplicó la regla de estado", "proyecto", projectID, "issue", number, "error", err)
		}
	}
	s.issues.OnAssigned = func(ctx context.Context, projectID uuid.UUID, number int) {
		if err := s.OnIssueAssigned(ctx, projectID, number); err != nil {
			slog.WarnContext(ctx, "tableros: no se aplicó la regla de asignar", "proyecto", projectID, "issue", number, "error", err)
		}
	}
}

// Board es un tablero.
type Board struct {
	ID            uuid.UUID
	OrgID         uuid.UUID
	Number        int
	Title         string
	Description   string
	Visibility    string
	CreatedBy     *uuid.UUID
	CreatedByName string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ClosedAt      *time.Time
	Items         int // solo en la lista
	// ArchiveAfterDays: archiva solo lo cerrado hace más de estos días; 0, no (archivar_solo.go).
	ArchiveAfterDays int
}

// Closed dice si está cerrado.
func (b Board) Closed() bool { return b.ClosedAt != nil }

// Path es la ruta del tablero: /equipo/tableros/3.
func (b Board) Path(orgSlug string) string {
	return "/" + orgSlug + "/tableros/" + itoa(b.Number)
}

func boardOf(r store.Board) Board {
	b := Board{
		ID: r.ID, OrgID: r.OrgID, Number: int(r.Number), Title: r.Title, Description: r.Description, Visibility: r.Visibility,
		ArchiveAfterDays: int(r.ArchiveAfterDays),
		CreatedBy:        r.CreatedBy, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
	}
	if r.ClosedAt.Valid {
		t := r.ClosedAt.Time
		b.ClosedAt = &t
	}
	return b
}

// BoardInput es lo que se pide para crear o editar un tablero.
type BoardInput struct {
	Title       string
	Description string
	Visibility  string // por defecto internal
}

func cleanBoard(in BoardInput) (BoardInput, error) {
	in.Title = strings.Join(strings.Fields(in.Title), " ")
	if n := len([]rune(in.Title)); n < 1 || n > 80 {
		return in, ErrTitle
	}
	in.Description = strings.TrimSpace(in.Description)
	if len([]rune(in.Description)) > 2000 {
		in.Description = string([]rune(in.Description)[:2000])
	}
	switch in.Visibility {
	case "":
		in.Visibility = authz.VisInternal
	case authz.VisPrivate, authz.VisInternal, authz.VisPublic:
	default:
		return in, ErrVisibility
	}
	return in, nil
}

func (s *Service) inTx(ctx context.Context, f func(ctx context.Context, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := f(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// checkPublic rechaza un tablero público en una organización privada.
func checkPublic(ctx context.Context, q store.Querier, orgID uuid.UUID, visibility string) error {
	if visibility != authz.VisPrivate { // el tope de toda la instalación (internal/politica)
		most, err := politica.MaxVisibility(ctx, q)
		if err != nil {
			return err
		}
		if !(politica.Limits{MaxVisibility: most}).Allows(visibility) {
			return ErrAboveCap
		}
	}
	if visibility != authz.VisPublic {
		return nil
	}
	org, err := q.GetOrg(ctx, orgID)
	if err == nil && org.Private {
		return ErrPrivateOrg
	}
	return err
}

// Create crea un tablero con lo que casi todos quieren: un campo «Estado» (Por hacer, En curso, Hecho), las vistas Tabla y
// Tablero, y las reglas «al añadir, Por hacer», «al cerrar, Hecho» y «al reabrir, Por hacer».
func (s *Service) Create(ctx context.Context, orgID uuid.UUID, actor conv.Actor, in BoardInput) (Board, error) {
	in, err := cleanBoard(in)
	if err != nil {
		return Board{}, err
	}
	var out store.Board
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := checkPublic(ctx, q, orgID, in.Visibility); err != nil {
			return err
		}
		n, err := q.NextBoardNumber(ctx, orgID)
		if err != nil {
			return err
		}
		out, err = q.InsertBoard(ctx, store.InsertBoardParams{
			OrgID: orgID, Number: n, Title: in.Title, Description: in.Description, Visibility: in.Visibility, CreatedBy: actor.UserID, CreatedByName: actor.Name,
		})
		if err != nil {
			return err
		}
		f, err := q.InsertBoardField(ctx, store.InsertBoardFieldParams{BoardID: out.ID, Name: "Estado", Kind: KindSelect})
		if err != nil {
			return err
		}
		var opts [3]store.BoardOption
		for i, o := range []struct{ name, color, desc string }{
			{"Por hacer", "6b7280", "Todavía nadie lo trabaja."},
			{"En curso", "2f6fed", "Alguien lo está trabajando."},
			{"Hecho", "1a8754", "Terminado."},
		} {
			if opts[i], err = q.InsertBoardOption(ctx, store.InsertBoardOptionParams{FieldID: f.ID, Name: o.name, Color: o.color, Description: o.desc}); err != nil {
				return err
			}
		}
		for trig, opt := range map[string]uuid.UUID{TriggerAdded: opts[0].ID, TriggerClosed: opts[2].ID, TriggerReopened: opts[0].ID} {
			if err := q.UpsertBoardRule(ctx, store.UpsertBoardRuleParams{BoardID: out.ID, Trigger: trig, FieldID: f.ID, OptionID: opt}); err != nil {
				return err
			}
		}
		for _, v := range []struct {
			name, layout string
			cfg          ViewConfig
		}{
			{"Tabla", LayoutTable, ViewConfig{Columns: []string{ColTitle, ColStatus, ColAssignees, f.ID.String()}}},
			{"Tablero", LayoutBoard, ViewConfig{Field: f.ID.String()}},
		} {
			if _, err := q.InsertBoardView(ctx, store.InsertBoardViewParams{BoardID: out.ID, Name: v.name, Layout: v.layout, Config: v.cfg.JSON()}); err != nil {
				return err
			}
		}
		return nil
	})
	return boardOf(out), err
}

// Get devuelve el tablero número n de una organización.
func (s *Service) Get(ctx context.Context, orgID uuid.UUID, number int) (Board, error) {
	r, err := s.q.GetBoard(ctx, store.GetBoardParams{OrgID: orgID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Board{}, ErrNotFound
	}
	return boardOf(r), err
}

// List devuelve los tableros de la organización (los abiertos primero), con su número de ítems. readable dice qué proyectos
// puede leer quien mira: los ítems de los demás no se cuentan.
func (s *Service) List(ctx context.Context, orgID uuid.UUID, readable func(projectID uuid.UUID) bool) ([]Board, error) {
	rows, err := s.q.ListBoards(ctx, orgID)
	if err != nil {
		return nil, err
	}
	counts, err := s.q.CountBoardItems(ctx, orgID)
	if err != nil {
		return nil, err
	}
	items := map[uuid.UUID]int{}
	for _, c := range counts {
		if c.ProjectID == nil || readable(*c.ProjectID) {
			items[c.BoardID] += int(c.N)
		}
	}
	out := make([]Board, 0, len(rows))
	for _, r := range rows {
		b := boardOf(r)
		b.Items = items[b.ID]
		out = append(out, b)
	}
	return out, nil
}

type seenKey struct{}

// WithSeen ata a Update el título y la descripción que tenía delante quien edita: si ya son otros, devuelve conv.ErrStale y
// no escribe nada.
func WithSeen(ctx context.Context, title, description string) context.Context {
	return context.WithValue(ctx, seenKey{}, [2]string{title, description})
}

// Update cambia título, descripción y visibilidad.
func (s *Service) Update(ctx context.Context, b Board, in BoardInput) (Board, error) {
	return s.Apply(ctx, b, Patch{Input: &in})
}

// Patch es lo que cambia de un tablero de una vez; lo que va a nil se queda como está.
type Patch struct {
	Closed      *bool
	Input       *BoardInput // título, descripción y visibilidad
	ArchiveDays *int
}

// Apply escribe el cambio en una sola transacción: entra entero o no entra nada. Reabrir va antes que lo demás y cerrar,
// después, porque un tablero cerrado no se edita.
func (s *Service) Apply(ctx context.Context, b Board, p Patch) (Board, error) {
	out := b
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		setClosed := func(closed bool) error {
			r, err := q.SetBoardClosed(ctx, store.SetBoardClosedParams{ID: b.ID, Closed: closed})
			if err == nil {
				out = boardOf(r)
			}
			return err
		}
		if p.Closed != nil && !*p.Closed && out.Closed() {
			if err := setClosed(false); err != nil {
				return err
			}
		}
		var err error
		if p.Input != nil {
			if out, err = s.update(ctx, q, out, *p.Input); err != nil {
				return err
			}
		}
		if p.ArchiveDays != nil && *p.ArchiveDays != out.ArchiveAfterDays {
			if out, err = s.SetArchiveAfter(ctx, out, *p.ArchiveDays); err != nil {
				return err
			}
		}
		if p.Closed != nil && *p.Closed && !out.Closed() {
			return setClosed(true)
		}
		return nil
	})
	if err != nil {
		return b, err
	}
	return out, nil
}

func (s *Service) update(ctx context.Context, q *store.Queries, b Board, in BoardInput) (Board, error) {
	if b.Closed() {
		return b, ErrClosed
	}
	in, err := cleanBoard(in)
	if err != nil {
		return b, err
	}
	if err := checkPublic(ctx, q, b.OrgID, in.Visibility); err != nil {
		return b, err
	}
	if seen, ok := ctx.Value(seenKey{}).([2]string); ok {
		// Con la fila bloqueada: otra edición no se cuela entre mirar y escribir.
		if _, err := q.LockBoardRow(ctx, b.ID); err != nil {
			return b, err
		}
		now, err := q.GetBoard(ctx, store.GetBoardParams{OrgID: b.OrgID, Number: int32(b.Number)})
		if err != nil {
			return b, err
		}
		// Un formulario devuelve los saltos como CRLF, se hayan guardado como se hayan guardado.
		lf := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
		// Mandar lo que ya hay (un doble clic) no es un choque.
		changed := lf(seen[0]) != lf(now.Title) || lf(seen[1]) != lf(now.Description)
		if changed && (lf(in.Title) != lf(now.Title) || lf(in.Description) != lf(now.Description)) {
			return b, conv.ErrStale
		}
	}
	r, err := q.UpdateBoard(ctx, store.UpdateBoardParams{ID: b.ID, Title: in.Title, Description: in.Description, Visibility: in.Visibility})
	if err != nil {
		return b, err
	}
	return boardOf(r), nil
}

// SetClosed cierra o reabre un tablero. Un tablero cerrado se conserva y se puede leer, pero no cambia.
func (s *Service) SetClosed(ctx context.Context, b Board, closed bool) (Board, error) {
	r, err := s.q.SetBoardClosed(ctx, store.SetBoardClosedParams{ID: b.ID, Closed: closed})
	return boardOf(r), err
}

// Delete borra el tablero con sus ítems, campos y vistas. Los issues no se tocan.
func (s *Service) Delete(ctx context.Context, b Board) error { return s.q.DeleteBoard(ctx, b.ID) }

func (s *Service) touch(ctx context.Context, b Board) { _ = s.q.TouchBoard(ctx, b.ID) }

func (s *Service) open(b Board) error {
	if b.Closed() {
		return ErrClosed
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: !t.IsZero()} }

func dateOf(d pgtype.Date) time.Time {
	if !d.Valid {
		return time.Time{}
	}
	return time.Date(d.Time.Year(), d.Time.Month(), d.Time.Day(), 0, 0, 0, 0, time.UTC)
}
