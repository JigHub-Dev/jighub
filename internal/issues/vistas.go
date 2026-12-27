package issues

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Búsquedas guardadas de la cuenta: las de «Issues» (/issues) y, con la misma tabla, las de discusiones y de proyectos
// (kind). Las de issues son sobre todos los proyectos que lee. A diferencia de los filtros
// de un proyecto (filtros.go) no se comparten ni avisan. Guardar una no amplía nada: al abrirla se busca con los permisos de
// quien mira, y `yo` es quien mira. Quien llama ya comprobó que userID es la cuenta propia.

// MaxViews es cuántas guarda una cuenta de cada clase.
const MaxViews = 20

// Clases de búsqueda guardada.
const (
	ViewIssues      = "issues"
	ViewDiscussions = "discusiones"
	ViewProjects    = "proyectos"
)

// ViewKinds son las clases, en orden.
var ViewKinds = []string{ViewIssues, ViewDiscussions, ViewProjects}

// ValidViewKind dice si la clase existe.
func ValidViewKind(kind string) bool {
	return slices.Contains(ViewKinds, kind)
}

var (
	ErrView      = idioma.NuevoError(textos.IssuesEBusquedaNoExiste)
	ErrViewTaken = idioma.NuevoError(textos.IssuesEBusquedaRepetida)
	ErrViewLimit = idioma.NuevoError(textos.IssuesEBusquedaTope)
	ErrViewKind  = idioma.NuevoError(textos.IssuesEBusquedaClase)
)

// View es una búsqueda con nombre.
type View struct {
	ID        uuid.UUID
	Name      string
	Search    string // las de issues, en la forma canónica de Query.String; las demás, como se escribieron
	Kind      string // ViewIssues, ViewDiscussions o ViewProjects
	CreatedAt time.Time
	UpdatedAt time.Time
}

const viewCols = `id, name, search, kind, created_at, updated_at`

func scanView(row pgx.Row) (View, error) {
	var v View
	err := row.Scan(&v.ID, &v.Name, &v.Search, &v.Kind, &v.CreatedAt, &v.UpdatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return View{}, ErrView
	case isTaken(err):
		return View{}, ErrViewTaken
	}
	return v, err
}

// cleanViewSearch es la búsqueda como se guarda. Las de issues se escriben en su forma canónica; las otras las valida quien
// las guarda (su lenguaje vive en otro paquete) y aquí solo se miden.
func cleanViewSearch(kind, search string) (string, error) {
	if kind == ViewIssues {
		return cleanFilterSearch(search)
	}
	search = strings.TrimSpace(search)
	if n := utf8.RuneCountInString(search); n < 1 || n > MaxFilterSearch {
		return "", ErrFilterSearch
	}
	return search, nil
}

// Views son las de issues de la cuenta, por nombre.
func (s *Service) Views(ctx context.Context, userID uuid.UUID) ([]View, error) {
	return s.ViewsOf(ctx, userID, ViewIssues)
}

// ViewsOf son las de una clase.
func (s *Service) ViewsOf(ctx context.Context, userID uuid.UUID, kind string) ([]View, error) {
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `SELECT `+viewCols+` FROM user_issue_views WHERE user_id = $1 AND kind = $2 ORDER BY lower(name)`, userID, kind)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (View, error) { return scanView(r) })
}

// CreateView guarda una búsqueda de issues.
func (s *Service) CreateView(ctx context.Context, userID uuid.UUID, name, search string) (View, error) {
	return s.CreateViewOf(ctx, userID, ViewIssues, name, search)
}

// CreateViewOf guarda una búsqueda de esa clase.
func (s *Service) CreateViewOf(ctx context.Context, userID uuid.UUID, kind, name, search string) (View, error) {
	if !ValidViewKind(kind) {
		return View{}, ErrViewKind
	}
	name, err := cleanFilterName(name)
	if err != nil {
		return View{}, err
	}
	if search, err = cleanViewSearch(kind, search); err != nil {
		return View{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return View{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Sin el candado, dos peticiones a la vez cuentan lo mismo y pasan el tope.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('vistas:' || $1::text, 0))`, userID.String()); err != nil {
		return View{}, err
	}
	v, err := scanView(tx.QueryRow(ctx, `INSERT INTO user_issue_views (user_id, name, search, kind)
SELECT $1, $2, $3, $5 WHERE (SELECT count(*) FROM user_issue_views WHERE user_id = $1 AND kind = $5) < $4
RETURNING `+viewCols, userID, name, search, MaxViews, kind))
	if errors.Is(err, ErrView) {
		return View{}, ErrViewLimit
	} else if err != nil {
		return View{}, err
	}
	return v, tx.Commit(ctx)
}

// UpdateView cambia el nombre o la búsqueda; lo que va en nil se queda.
func (s *Service) UpdateView(ctx context.Context, userID, id uuid.UUID, name, search *string) (View, error) {
	var newName, newSearch *string
	if name != nil {
		n, err := cleanFilterName(*name)
		if err != nil {
			return View{}, err
		}
		newName = &n
	}
	if search != nil {
		var kind string
		switch err := s.pool.QueryRow(ctx, `SELECT kind FROM user_issue_views WHERE id = $1 AND user_id = $2`, id, userID).Scan(&kind); {
		case errors.Is(err, pgx.ErrNoRows):
			return View{}, ErrView
		case err != nil:
			return View{}, err
		}
		q, err := cleanViewSearch(kind, *search)
		if err != nil {
			return View{}, err
		}
		newSearch = &q
	}
	return scanView(s.pool.QueryRow(ctx, `UPDATE user_issue_views SET name = coalesce($3, name), search = coalesce($4, search),
updated_at = now() WHERE id = $1 AND user_id = $2 RETURNING `+viewCols, id, userID, newName, newSearch))
}

// DeleteView borra una de la cuenta.
func (s *Service) DeleteView(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM user_issue_views WHERE id = $1 AND user_id = $2`, id, userID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrView
	}
	return err
}
