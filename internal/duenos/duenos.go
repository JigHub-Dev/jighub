// Package duenos revisa un CODEOWNERS contra las cuentas y los equipos que existen: qué responsables no son nadie y por eso
// no van a recibir ninguna petición de revisión (docs/diseno/QUIEN-REVISA-UNA-RUTA.md).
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

const (
	maxNames = 200 // responsables distintos que se comprueban
	maxLines = 10  // líneas que se citan de cada uno
)

// Unknown es un responsable que no es ninguna cuenta ni ningún equipo de la organización.
type Unknown struct {
	Owner string
	Lines []int
}

// owners son los responsables distintos de f, en orden de aparición, con las líneas que los nombran.
func owners(f *codeowners.File) []Unknown {
	if f == nil {
		return nil
	}
	var names []Unknown
	at := map[string]int{}
	for _, r := range f.Rules {
		for _, o := range r.Owners {
			key := strings.ToLower(o)
			i, seen := at[key]
			if !seen {
				if len(names) >= maxNames {
					continue
				}
				i = len(names)
				at[key] = i
				names = append(names, Unknown{Owner: o})
			}
			if len(names[i].Lines) < maxLines && !slices.Contains(names[i].Lines, r.Line) {
				names[i].Lines = append(names[i].Lines, r.Line)
			}
		}
	}
	return names
}

// accounts son las cuentas que names nombra, por el nombre en minúsculas, leídas a la vez y no una por responsable.
func accounts(ctx context.Context, q store.Querier, names []Unknown) (map[string]store.User, error) {
	var handles []string
	for _, n := range names {
		if !strings.Contains(n.Owner, "/") {
			handles = append(handles, strings.ToLower(n.Owner))
		}
	}
	return antes.Users(ctx, q, handles)
}

// Unknowns son los responsables de f que no existen, en orden de aparición.
func Unknowns(ctx context.Context, q store.Querier, org store.Organization, f *codeowners.File) ([]Unknown, error) {
	names := owners(f)
	if len(names) == 0 {
		return nil, nil
	}
	ctx = rls.WithOrg(ctx, org.ID)
	slugs, err := antes.OrgSlugs(ctx, q, org.ID, org.Slug)
	if err != nil {
		return nil, err
	}
	users, err := accounts(ctx, q, names)
	if err != nil {
		return nil, err
	}
	var out []Unknown
	for _, n := range names {
		slug, team, cut := strings.Cut(strings.ToLower(n.Owner), "/")
		if !cut {
			if _, found := users[slug]; !found {
				out = append(out, n)
			}
			continue
		}
		if !slices.Contains(slugs, slug) {
			out = append(out, n)
			continue
		}
		_, err := q.GetTeamBySlug(ctx, store.GetTeamBySlugParams{OrgID: org.ID, Slug: team})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out = append(out, n)
		case err != nil:
			return nil, err
		}
	}
	return out, nil
}
