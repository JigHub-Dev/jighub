package issues

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/diferido"
	"jighub/internal/notify"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Filtros guardados (docs/diseno/FILTROS-GUARDADOS.md): búsquedas de issues con nombre, propias o compartidas con el proyecto, y
// el aviso opcional de lo que entra en una. Quien llama ya comprobó con Can() que la cuenta lee el proyecto y dice en FilterUser
// si hace triaje; aquí se decide qué filtro ve y cuál puede cambiar.

// Topes, todos por proyecto.
const (
	MaxSharedFilters  = 20
	MaxOwnFilters     = 20  // por cuenta
	MaxFilterAlerts   = 10  // por cuenta
	MaxFilterName     = 60  // caracteres
	MaxFilterSearch   = 500 // caracteres
	MaxFilterMatches  = 500 // con más resultados no hay aviso
	filterMatchesPage = 100
)

var (
	ErrFilter           = errors.New("ese filtro no existe")
	ErrFilterName       = errors.New("el nombre del filtro debe tener entre 1 y 60 caracteres")
	ErrFilterSearch     = errors.New("la búsqueda del filtro debe tener entre 1 y 500 caracteres")
	ErrFilterTerms      = errors.New("son demasiados valores: como mucho 20 en cada calificador")
	ErrFilterTaken      = errors.New("ya hay un filtro con ese nombre")
	ErrFilterLimit      = errors.New("llegaste al máximo de 20 filtros en esta lista: borra alguno para guardar otro")
	ErrFilterTriage     = errors.New("los filtros compartidos los cambia quien puede clasificar issues (rol Contribuidor o superior)")
	ErrFilterAlertLimit = errors.New("ya tienes 10 filtros con aviso en este proyecto: apaga alguno")
	ErrFilterBroad      = errors.New("ese filtro tiene más de 500 issues: estréchalo para activar el aviso")
	ErrFilterToken      = errors.New("con este token no se puede encender un aviso: usa uno personal o de agente que siga vigente")
)

// FilterUser es quien usa los filtros de un proyecto.
type FilterUser struct {
	ID     uuid.UUID // uuid.Nil: sin sesión
	Name   string    // lo que vale `yo` en la búsqueda
	Triage bool      // project.land
	// Token es el alcance del token con el que se pide; nil con una sesión. Lo que deje actuando más tarde queda limitado a él.
	Token *authz.TokenScope
}

// SavedFilter es un filtro que quien mira puede ver: compartido o suyo.
type SavedFilter struct {
	ID        uuid.UUID
	Name      string
	Search    string // en la forma canónica de Query.String
	Shared    bool
	Pinned    bool
	Alert     bool // quien mira tiene el aviso encendido
	TooBroad  bool // y está en pausa por pasar de MaxFilterMatches
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Editable dice si u puede cambiarlo y borrarlo. Uno propio solo lo ve su dueña.
func (f SavedFilter) Editable(u FilterUser) bool {
	if u.ID == uuid.Nil {
		return false
	}
	return !f.Shared || u.Triage
}

// NewFilter es lo que se pide para guardar uno.
type NewFilter struct {
	Name, Search   string
	Shared, Pinned bool
}

// FilterChange es lo que se cambia; lo que va en nil se queda.
type FilterChange struct {
	Name, Search *string
	Pinned       *bool
}

func cleanFilterName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxFilterName {
		return "", ErrFilterName
	}
	return name, nil
}

// cleanFilterSearch deja la búsqueda como la escribe la lista.
func cleanFilterSearch(search string) (string, error) {
	if utf8.RuneCountInString(search) > MaxFilterSearch {
		return "", ErrFilterSearch
	}
	q := ParseQuery(search)
	if q.TooBig {
		return "", ErrFilterTerms
	}
	search = q.String()
	if n := utf8.RuneCountInString(search); n < 1 || n > MaxFilterSearch {
		return "", ErrFilterSearch
	}
	return search, nil
}

func savedFilter(r store.GetIssueFilterRow) SavedFilter {
	return SavedFilter{ID: r.ID, Name: r.Name, Search: r.Search, Shared: r.OwnerID == nil, Pinned: r.Pinned, Alert: r.Alert, TooBroad: r.TooBroad,
		CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
}

// Filters son los compartidos del proyecto y los de u, los compartidos primero y cada grupo por nombre.
func (s *Service) Filters(ctx context.Context, p conv.Project, u FilterUser) ([]SavedFilter, error) {
	rows, err := s.q.ListIssueFilters(ctx, store.ListIssueFiltersParams{ProjectID: p.ID, UserID: u.ID})
	if err != nil {
		return nil, err
	}
	out := make([]SavedFilter, 0, len(rows))
	for _, r := range rows {
		out = append(out, savedFilter(store.GetIssueFilterRow(r)))
	}
	return out, nil
}

// Filter es uno que u puede ver; el de otra persona no existe.
func (s *Service) Filter(ctx context.Context, p conv.Project, u FilterUser, id uuid.UUID) (SavedFilter, error) {
	r, err := s.q.GetIssueFilter(ctx, store.GetIssueFilterParams{ProjectID: p.ID, ID: id, UserID: u.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return SavedFilter{}, ErrFilter
	} else if err != nil {
		return SavedFilter{}, err
	}
	return savedFilter(r), nil
}

// editable es Filter cuando además se va a cambiar.
func (s *Service) editable(ctx context.Context, p conv.Project, u FilterUser, id uuid.UUID) (SavedFilter, error) {
	f, err := s.Filter(ctx, p, u, id)
	if err != nil {
		return f, err
	}
	if !f.Editable(u) {
		return SavedFilter{}, ErrFilterTriage
	}
	return f, nil
}

// CreateFilter guarda un filtro nuevo de u, o del proyecto si es compartido.
func (s *Service) CreateFilter(ctx context.Context, p conv.Project, u FilterUser, in NewFilter) (SavedFilter, error) {
	if u.ID == uuid.Nil {
		return SavedFilter{}, ErrFilter
	}
	if in.Shared && !u.Triage {
		return SavedFilter{}, ErrFilterTriage
	}
	name, err := cleanFilterName(in.Name)
	if err != nil {
		return SavedFilter{}, err
	}
	search, err := cleanFilterSearch(in.Search)
	if err != nil {
		return SavedFilter{}, err
	}
	arg := store.CreateIssueFilterParams{ProjectID: p.ID, Name: name, Search: search, Pinned: in.Pinned, CreatedBy: u.ID, MaxTotal: MaxSharedFilters}
	if !in.Shared {
		arg.OwnerID, arg.MaxTotal = &u.ID, MaxOwnFilters
	}
	var id uuid.UUID
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// Sin el candado, dos peticiones a la vez cuentan lo mismo y pasan el tope.
		if err := q.LockIssueRelations(ctx, "filtros:"+p.ID.String()); err != nil {
			return err
		}
		var err error
		id, err = q.CreateIssueFilter(ctx, arg)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return SavedFilter{}, ErrFilterLimit
	case isTaken(err):
		return SavedFilter{}, ErrFilterTaken
	case err != nil:
		return SavedFilter{}, err
	}
	return s.Filter(ctx, p, u, id)
}

// UpdateFilter cambia nombre, búsqueda o fijado. Si cambia la búsqueda, los avisos vuelven a empezar la cuenta.
func (s *Service) UpdateFilter(ctx context.Context, p conv.Project, u FilterUser, id uuid.UUID, in FilterChange) (SavedFilter, error) {
	f, err := s.editable(ctx, p, u, id)
	if err != nil {
		return SavedFilter{}, err
	}
	name, search, pinned := f.Name, f.Search, f.Pinned
	if in.Name != nil {
		if name, err = cleanFilterName(*in.Name); err != nil {
			return SavedFilter{}, err
		}
	}
	if in.Search != nil {
		if search, err = cleanFilterSearch(*in.Search); err != nil {
			return SavedFilter{}, err
		}
	}
	if in.Pinned != nil {
		pinned = *in.Pinned
	}
	// Antes de cambiarla: con un token, el aviso propio no puede pasar a evaluar lo que él pide con más alcance del que tiene.
	if search != f.Search && f.Alert && u.Token != nil {
		if err := s.narrowFilterAlert(ctx, u, id); err != nil {
			return SavedFilter{}, err
		}
	}
	n, err := s.q.UpdateIssueFilter(ctx, store.UpdateIssueFilterParams{ProjectID: p.ID, ID: id, Name: name, Search: search, Pinned: pinned})
	switch {
	case isTaken(err):
		return SavedFilter{}, ErrFilterTaken
	case err != nil:
		return SavedFilter{}, err
	case n == 0:
		return SavedFilter{}, ErrFilter
	}
	if search != f.Search {
		if err := s.q.ResetIssueFilterAlerts(ctx, id); err != nil {
			return SavedFilter{}, err
		}
	}
	return s.Filter(ctx, p, u, id)
}

// DeleteFilter borra un filtro y sus avisos.
func (s *Service) DeleteFilter(ctx context.Context, p conv.Project, u FilterUser, by authz.Actor, id uuid.UUID) error {
	if _, err := s.editable(ctx, p, u, id); err != nil {
		return err
	}
	return papelera.Delete(ctx, s.pool, by, papelera.What{Kind: papelera.IssueFilter, ID: id, Org: p.OrgID, Project: p.ID}, func(ctx context.Context, tx pgx.Tx) error {
		n, err := store.New(tx).DeleteIssueFilter(ctx, store.DeleteIssueFilterParams{ProjectID: p.ID, ID: id})
		if err == nil && n == 0 {
			return ErrFilter
		}
		return err
	})
}

// SetFilterAlert enciende o apaga el aviso de u en un filtro que ve. Lo que ya cumple al encenderlo no se avisa. Encendido con
// un token, queda limitado a él (filtros_alcance.go).
func (s *Service) SetFilterAlert(ctx context.Context, p conv.Project, u FilterUser, id uuid.UUID, on bool) error {
	f, err := s.Filter(ctx, p, u, id)
	if err != nil {
		return err
	}
	if u.ID == uuid.Nil {
		return ErrFilter
	}
	if !on {
		return s.q.DeleteIssueFilterAlert(ctx, store.DeleteIssueFilterAlertParams{FilterID: id, UserID: u.ID})
	}
	limit, err := diferido.Of(ctx, s.pool, u.ID, u.Token)
	if errors.Is(err, diferido.ErrNoLimit) {
		return ErrFilterToken
	} else if err != nil {
		return err
	}
	if f.Alert {
		return s.takeFilterAlert(ctx, u, id, limit)
	}
	var within []authz.Actor
	if limit.Kind != "" {
		owner, err := s.q.GetUser(ctx, u.ID)
		if err != nil {
			return err
		}
		var alive bool
		if within, alive, err = diferido.Actors(ctx, s.pool, s.Now(), authz.ActorOf(owner), limit); err != nil {
			return err
		} else if !alive {
			return ErrFilterToken
		}
	}
	// Con la misma vara que la pasada de fondo, no con lo que alcance esta petición: si no, la diferencia saldría como aviso.
	found, over, err := Matching(ctx, s.q, u.ID, p, ParseQuery(f.Search).Resolve(u.Name), MaxFilterMatches, within...)
	if err != nil {
		return err
	}
	if over {
		return ErrFilterBroad
	}
	seen := make([]int32, 0, len(found))
	for _, m := range found {
		seen = append(seen, m.Number)
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "filtros:"+p.ID.String()); err != nil {
			return err
		}
		n, err := q.CountIssueFilterAlerts(ctx, store.CountIssueFilterAlertsParams{UserID: u.ID, ProjectID: p.ID})
		if err != nil {
			return err
		}
		if n >= MaxFilterAlerts {
			return ErrFilterAlertLimit
		}
		if err := q.CreateIssueFilterAlert(ctx, store.CreateIssueFilterAlertParams{FilterID: id, ProjectID: p.ID, UserID: u.ID, Seen: seen}); err != nil {
			return err
		}
		if limit.Kind == "" {
			return nil
		}
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return errors.New("filtros: sin transacción")
		}
		// Solo la fila sin límite: la de otro token encendida a la vez se queda con el suyo.
		_, err = tx.Exec(ctx, writeAlertLimit+` WHERE a.filter_id = $1 AND a.user_id = $2 AND a.token_kind = ''`,
			id, u.ID, limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs)
		return err
	})
}

// FilterMatch es un issue que cumple la búsqueda de un filtro.
type FilterMatch struct {
	Number   int32
	AuthorID *uuid.UUID
}

// Matching da los issues de p que cumplen query tal como los ve ahora la cuenta user, sin cuerpos ni etiquetas. Lo de otros
// proyectos (sub-issues, bloqueos) cuenta solo si ella los lee: el aviso corre sin petición suya, y ni puede dar por libre o
// terminado lo que en su pantalla no lo está ni contar lo que no ve. within son los límites del token con el que se encendió
// (diferido.Actors): otro proyecto cuenta solo si además lo alcanzan todos. Con más de max responde over y ninguno.
func Matching(ctx context.Context, qr store.Querier, user uuid.UUID, p conv.Project, query Query, max int, within ...authz.Actor) (found []FilterMatch, over bool, err error) {
	s := &Service{q: qr}
	// Sin poder comprobar un permiso no hay resultado: darlo por no leído cambiaría qué entra en el filtro.
	var unchecked error
	reader, base := notify.NewReader(qr), ctx
	ctx = conv.WithReadable(ctx, func(_ context.Context, id uuid.UUID) bool {
		ok, err := reader.User(base, user, id)
		if ok && err == nil {
			ok, err = diferido.AllRead(base, qr, within, id)
		}
		if err != nil {
			unchecked = err
		}
		return ok && err == nil
	})
	// `cola:` cuenta solo si ella es miembro, y también quien encendió el aviso con su token.
	ctx = conv.WithMember(ctx, func(_ context.Context, id uuid.UUID) bool {
		u, err := qr.GetUser(base, user)
		if err != nil {
			unchecked = err
			return false
		}
		pr, err := qr.GetProjectByID(base, id)
		if err != nil {
			unchecked = err
			return false
		}
		az, in := authz.New(qr), authz.WithoutOrigin(authz.WithSession(base, nil))
		for _, a := range append([]authz.Actor{authz.ActorOf(u)}, within...) {
			if !az.Member(in, a, authz.ProjectRes(pr)) {
				return false
			}
		}
		return true
	})
	params, empty, err := s.params(ctx, []conv.Project{p}, query)
	if err == nil {
		err = unchecked
	}
	if err != nil || empty {
		return nil, false, err
	}
	open, closed, err := s.counts(ctx, params)
	if err != nil {
		return nil, false, err
	}
	if stateTotal(query.State, open, closed) > max {
		return nil, true, nil
	}
	params.Sort, params.PinnedFirst = "antiguos", false
	for skip := 0; skip < max; skip += filterMatchesPage {
		params.SkipRows, params.MaxRows = int32(skip), filterMatchesPage
		rows, err := qr.ListIssues(ctx, params)
		if err != nil {
			return nil, false, err
		}
		for _, r := range rows {
			found = append(found, FilterMatch{Number: r.Number, AuthorID: r.AuthorID})
		}
		if len(rows) < filterMatchesPage {
			break
		}
	}
	return found, false, nil
}

func isTaken(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}
