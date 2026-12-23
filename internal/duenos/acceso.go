package duenos

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/codeowners"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// maxTeamMembers es cuántos de un equipo se miran hasta dar con uno que pueda leer.
const maxTeamMembers = 100

// Shut son los responsables de f que existen pero no pueden leer el proyecto, y por eso no van a poder revisar nada: una
// cuenta sin acceso (o desactivada) o un equipo en el que nadie lo tiene. reads dice si una cuenta lee el proyecto. Los que no
// existen no salen aquí (Unknowns). Es el mapa de quién tiene acceso: solo se le enseña a quien ya puede verlo.
func Shut(ctx context.Context, q store.Querier, org store.Organization, f *codeowners.File, reads func(context.Context, store.User) bool) ([]Unknown, error) {
	names := owners(f)
	if len(names) == 0 {
		return nil, nil
	}
	scoped := rls.WithOrg(ctx, org.ID)
	slugs, err := antes.OrgSlugs(scoped, q, org.ID, org.Slug)
	if err != nil {
		return nil, err
	}
	var out []Unknown
	for _, n := range names {
		slug, team, cut := strings.Cut(strings.ToLower(n.Owner), "/")
		if !cut {
			u, err := antes.User(ctx, q, n.Owner)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return nil, err
			case !reads(ctx, u):
				out = append(out, n)
			}
			continue
		}
		if !slices.Contains(slugs, slug) {
			continue
		}
		t, err := q.GetTeamBySlug(scoped, store.GetTeamBySlugParams{OrgID: org.ID, Slug: team})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		members, err := q.ListTeamMembers(scoped, t.ID)
		if err != nil {
			return nil, err
		}
		if len(members) > maxTeamMembers { // sin mirar a todos no se acusa a nadie
			continue
		}
		some := false
		for _, m := range members {
			u, err := antes.User(ctx, q, m.Handle)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if reads(ctx, u) {
				some = true
				break
			}
		}
		if !some {
			out = append(out, n)
		}
	}
	return out, nil
}
