package conv

// Citas entre organizaciones (`otra-org/proyecto#7`). La fila de conv_refs es de quien cita y la ve además la organización
// citada (política de la tabla); lo demás de la otra organización se lee ensanchando el contexto solo para eso. Quién puede
// leer cada proyecto se sigue preguntando aparte (CanRead). Cerrar issues de otra organización no se hace.

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// seeing es ctx viendo además las organizaciones orgs: una cita toca dos. Las consultas siguen filtrando por id.
func seeing(ctx context.Context, orgs ...uuid.UUID) context.Context {
	sc := rls.From(ctx)
	if sc.Maintenance {
		return ctx
	}
	all := sc.Orgs()
	n := len(all)
	for _, o := range orgs {
		if o != uuid.Nil && !slices.Contains(all, o) {
			all = append(all, o)
		}
	}
	if len(all) == n {
		return ctx
	}
	return rls.WithOrgs(ctx, all...)
}

// orgNamed es la organización que se escribe slug, hoy o antes.
func orgNamed(ctx context.Context, q store.Querier, slug string) (store.Organization, bool, error) {
	o, err := q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		o, err = q.GetOrgByFormerSlug(ctx, slug)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Organization{}, false, nil
	}
	return o, err == nil, err
}

// readableSources son los proyectos que citan a sub y que quien mira puede leer, y el contexto con el que se leen sus citas.
func (s *Service) readableSources(ctx context.Context, sub Subject) (context.Context, []uuid.UUID, error) {
	all, err := s.q.ListRefSourceProjects(ctx, store.ListRefSourceProjectsParams{TargetProjectID: sub.Project.ID, TargetKind: sub.Kind, TargetKey: sub.Key})
	if err != nil {
		return ctx, nil, err
	}
	wide, out := ctx, []uuid.UUID{}
	for _, r := range all {
		var org uuid.UUID
		if r.OrgID != nil {
			org = *r.OrgID
		}
		if CanRead(seeing(ctx, org), sub.Project.ID, r.ProjectID) {
			wide, out = seeing(wide, org), append(out, r.ProjectID)
		}
	}
	return wide, out, nil
}

// blockedFrom dice si la cuenta que escribe está bloqueada en el proyecto citado o en su organización.
func blockedFrom(ctx context.Context, q *store.Queries, author, project, org uuid.UUID) (bool, error) {
	u, err := q.GetUser(ctx, author)
	if err != nil {
		return false, err
	}
	roots := []uuid.UUID{u.ID}
	if u.ResponsibleUserID != nil {
		roots = append(roots, *u.ResponsibleUserID)
	}
	if blocked, err := q.IsBlockedInProject(ctx, store.IsBlockedInProjectParams{ProjectID: project, Roots: roots}); err != nil || blocked {
		return blocked, err
	}
	_, err = q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: org, Roots: roots})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
