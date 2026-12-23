// Package antes resuelve un nombre escrito en un texto, un fichero o un cambio de jig que una cuenta, una organización o un
// proyecto tenían antes de cambiarlo. El nombre viejo queda reservado (renamed_names, project_redirects), así que solo puede
// ser de quien lo tuvo: donde un nombre decide permisos o avisos, el de antes sigue valiendo (docs/diseno/renombrar.md).
package antes

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// User es la cuenta que se llama name o, si ninguna, la que se llamaba así; pgx.ErrNoRows si el nombre no es de nadie.
func User(ctx context.Context, q store.Querier, name string) (store.User, error) {
	u, err := q.GetUserByHandleLower(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return q.GetUserByFormerHandle(ctx, strings.ToLower(name))
	}
	return u, err
}

// Users son las cuentas que nombran names, por el nombre tal como se escribió (de ahora o de antes).
func Users(ctx context.Context, q store.Querier, names []string) (map[string]store.User, error) {
	if len(names) == 0 {
		return nil, nil
	}
	now, err := q.UsersByHandles(ctx, names)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.User, len(names))
	for _, u := range now {
		out[u.Handle] = u
	}
	var rest []string
	for _, n := range names {
		if _, ok := out[n]; !ok {
			rest = append(rest, n)
		}
	}
	if len(rest) == 0 {
		return out, nil
	}
	former, err := q.UsersByFormerHandles(ctx, rest)
	if err != nil {
		return nil, err
	}
	for _, f := range former {
		out[f.Written] = f.User
	}
	return out, nil
}

// Now es el nombre de hoy de quien name nombraba antes; si name no es un nombre de antes (o no se puede saber), el mismo. Es
// para los filtros de búsqueda, que comparan con el nombre guardado.
func Now(ctx context.Context, q store.Querier, name string) string {
	switch name {
	case "", "*", "ninguno", "\x00": // los valores que no nombran a nadie
		return name
	}
	u, err := q.GetUserByFormerHandle(ctx, strings.ToLower(name))
	if err != nil {
		return name
	}
	return u.Handle
}

// OrgSlugs son los nombres con los que se puede escribir la organización: el de ahora (current), el primero, y los de antes.
func OrgSlugs(ctx context.Context, q store.Querier, org uuid.UUID, current string) ([]string, error) {
	former, err := q.ListFormerOrgSlugs(ctx, org)
	if err != nil {
		return nil, err
	}
	return append([]string{current}, slices.DeleteFunc(former, func(s string) bool { return s == current })...), nil
}

// Project es el proyecto de la organización que se escribe slug, hoy o antes; pgx.ErrNoRows si no hay ninguno. Uno que ya se
// traspasó a otra organización no cuenta: no hay referencias entre organizaciones.
func Project(ctx context.Context, q store.Querier, org uuid.UUID, slug string) (store.Project, error) {
	p, err := q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org, Slug: slug})
	if !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	id, err := q.GetProjectRedirect(rls.WithOrg(ctx, org), store.GetProjectRedirectParams{OrgID: org, Slug: slug})
	if err != nil {
		return store.Project{}, err
	}
	if id == nil { // el proyecto se borró; el nombre sigue reservado y no lleva a ninguno
		return store.Project{}, pgx.ErrNoRows
	}
	p, err = q.ProjectByID(ctx, *id)
	if err != nil || p.OrgID != org {
		return store.Project{}, pgx.ErrNoRows
	}
	return p, nil
}
