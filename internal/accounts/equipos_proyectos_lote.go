package accounts

// El acceso de un equipo a varios proyectos de una vez, desde la web y solo personas. Cada proyecto pasa por la misma función
// que sus Ajustes → Acceso: lo decide quien es dueño de ese proyecto. En bloque no se da el rol de dueño.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// TeamProject es un proyecto cuyo acceso administra quien pregunta, con lo que el equipo tiene dado directamente en él.
type TeamProject struct {
	Project store.Project
	Role    authz.Role // vacío: nada dado directamente
	grant   uuid.UUID
}

// ManagedTeamProjects son los proyectos de la organización en los que c decide el acceso, y lo que team tiene en cada uno.
func (s *Service) ManagedTeamProjects(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID) ([]TeamProject, error) {
	var all []store.Project
	direct := map[uuid.UUID]TeamProject{}
	err := s.tx(ctx, &org.ID, func(q *store.Queries) (err error) {
		if _, err := teamOf(ctx, q, org.ID, teamID); err != nil {
			return err
		}
		all, err = q.ListProjects(ctx, org.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	var out []TeamProject
	for _, p := range all {
		if s.az.Can(ctx, c.Actor, authz.ProjectAccess, authz.ProjectRes(p)) {
			out = append(out, TeamProject{Project: p})
		}
	}
	err = s.tx(ctx, &org.ID, func(q *store.Queries) error {
		for _, x := range out {
			roles, err := q.ListProjectRoles(ctx, x.Project.ID)
			if err != nil {
				return err
			}
			for _, r := range roles {
				if r.TeamID != nil && *r.TeamID == teamID {
					direct[x.Project.ID] = TeamProject{Role: authz.Role(r.Role), grant: r.ID}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Role, out[i].grant = direct[out[i].Project.ID].Role, direct[out[i].Project.ID].grant
	}
	return out, nil
}

// BulkTeamProjects da a team el rol en los proyectos marcados; con role vacío le quita lo que tenga dado directamente. Un
// proyecto que no administra quien lo pide no se nombra. En los saltados, Handle es el nombre corto del proyecto.
func (s *Service) BulkTeamProjects(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, projects []uuid.UUID, role authz.Role) (BulkResult, error) {
	var res BulkResult
	switch {
	case !c.Actor.IsHuman() || c.Actor.Token != nil:
		return res, errFijo(KindForbidden, textos.OrgCAccesoLoDecidePersona)
	case role == authz.RoleOwner:
		return res, errFijo(KindInvalid, textos.OrgCBloqueSinDueno)
	case role != "" && !role.Valid():
		return res, atField(errFijo(KindInvalid, textos.OrgCEligeRol), badLinkRole)
	case len(projects) == 0:
		return res, errFijo(KindInvalid, textos.OrgCSinProyectoMarcado)
	case len(projects) > MaxBulkMembers:
		return res, errCon1(KindInvalid, textos.OrgCProyectosDeUnaVez, MaxBulkMembers)
	}
	managed, err := s.ManagedTeamProjects(ctx, c, org, teamID)
	if err != nil {
		return res, err
	}
	want := map[uuid.UUID]bool{}
	for _, id := range projects {
		want[id] = true
	}
	found := false
	for _, x := range managed {
		if !want[x.Project.ID] {
			continue
		}
		found = true
		switch {
		case role == "" && x.Role == "":
			res.skip(x.Project.Slug, textos.OrgCSinAccesoDado.T(ctx))
		case role != "" && x.Role == role:
			res.skip(x.Project.Slug, textos.OrgCYaTeniaRol.T(ctx))
		case role == "":
			err = res.one(x.Project.ID, x.Project.Slug, func() error { return s.RemoveProjectRole(ctx, c, x.Project, x.grant) })
		default:
			err = res.one(x.Project.ID, x.Project.Slug, func() error { return s.SetProjectTeamRole(ctx, c, x.Project, teamID, role) })
		}
		if err != nil {
			return res, err
		}
	}
	if !found {
		return res, errFijo(KindForbidden, textos.OrgCNoAdministrasNinguno)
	}
	return res, nil
}
