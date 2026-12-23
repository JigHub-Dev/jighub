package searchwatch

// Lo que ve un token limitado a unos proyectos: solo las búsquedas que no pueden alcanzar nada fuera de su lista. Las demás no
// existen para él: ni se listan, ni se quitan, ni cuentan en su tope.

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/store"
)

// ErrScope es guardar, con un token limitado, una búsqueda que no se ciñe a sus proyectos. No dice si lo que nombra existe.
var ErrScope = errors.New("este token está limitado a unos proyectos: la búsqueda tiene que ceñirse a ellos con proyecto:organización/nombre")

// For es el servicio tal como lo ve quien pide con ese token; nil (sin token) lo ve todo.
func (s *Service) For(scope *authz.TokenScope) *Service {
	c := *s
	c.scope = scope
	return &c
}

// within dice si todo lo que la consulta puede alcanzar está en la lista del token. Sin proyecto:, org: alcanza también lo que se
// cree después en ella, y sin ninguno de los dos, cualquier proyecto.
func (s *Service) within(ctx context.Context, q store.Querier, query string) (bool, error) {
	if !s.scope.ListsProjects() {
		return true, nil
	}
	_, rng := codesearch.SplitRange(query)
	org, slug := rng.Org, ""
	if rng.Project != "" { // como lo lee codesearch.Targets
		before, after, found := strings.Cut(rng.Project, "/")
		switch {
		case !found:
			slug = rng.Project
		case rng.Org != "" && rng.Org != before:
			return false, nil
		default:
			org, slug = before, after
		}
	}
	if org == "" {
		return false, nil
	}
	o, err := q.GetOrgBySlug(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if rng.Project == "" {
		return s.scope.ReachesWholeOrg(o.ID), nil
	}
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: o.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.scope.ReachesProject(o.ID, p.ID), nil
}

// count son las búsquedas de user que cuentan para el tope: las que ve quien pide.
func (s *Service) count(ctx context.Context, tx pgx.Tx, user uuid.UUID) (int, error) {
	rows, err := tx.Query(ctx, `SELECT query FROM code_searches WHERE user_id = $1`, user)
	if err != nil {
		return 0, err
	}
	queries, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	n, q := 0, store.New(tx)
	for _, query := range queries {
		ok, err := s.within(ctx, q, query)
		if err != nil {
			return 0, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// reachable es ErrNotFound si quien pide no ve esa búsqueda, igual que si no existiera.
func (s *Service) reachable(ctx context.Context, user, id uuid.UUID) error {
	if !s.scope.ListsProjects() {
		return nil
	}
	var query string
	err := s.pool.QueryRow(ctx, `SELECT query FROM code_searches WHERE id = $1 AND user_id = $2`, id, user).Scan(&query)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	ok, err := s.within(ctx, s.q, query)
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}
