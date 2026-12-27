package accounts

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SetPropertiesOnProjects pone lo mismo en varios proyectos de org, nombrados por su nombre corto, o en ninguno: si alguno
// no está en la organización o no se puede cambiar, se dice cuál y no cambia nada.
func (s *Service) SetPropertiesOnProjects(ctx context.Context, c Caller, org store.Organization, slugs []string, values PropertyValues) error {
	var projects []store.Project
	var missing []string
	for _, slug := range slugs {
		p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		// El que no se puede leer contesta igual que el que no existe.
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !s.az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) {
			missing = append(missing, slug)
			continue
		}
		if err != nil {
			return err
		}
		projects = append(projects, p)
	}
	if len(missing) > 0 {
		return errVisto(KindInvalid, func(ctx context.Context) string {
			names := make([]string, len(missing))
			for i, m := range missing {
				names[i] = textos.OrgGEntreComillas.T(ctx, m)
			}
			return textos.OrgGNoExisteEnOrg.T(ctx, strings.Join(names, ", "))
		})
	}
	if len(projects) == 0 {
		return errFijo(KindInvalid, textos.OrgGDiEnQueProyectos)
	}
	return s.setProperties(ctx, c, org.ID, projects, values)
}
