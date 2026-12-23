package accounts

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// ConvertToOutside saca a una persona de la organización y la deja de colaboradora externa: conserva en cada proyecto el rol
// que tenía dado, el suyo o el de sus equipos, como acceso directo. Pierde los equipos, el rol base, los roles propios que le
// llegaban por un equipo y, como al sacarla, sus tokens y autorizaciones de aquí y todo lo de sus agentes. Como el resto de la
// gestión de miembros, solo lo hace una dueña con su sesión en la web. Devuelve en cuántos proyectos queda.
func (s *Service) ConvertToOutside(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID) (int, error) {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return 0, err
	}
	const reason = "pasó a colaborador externo"
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	var cut CutDone
	kept := 0
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return notFound("Esa cuenta no existe.")
		}
		old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return notFound("@%s no es de la organización.", u.Handle)
		}
		switch {
		case userID == c.Actor.ID:
			return invalid("A ti no te conviertes: pídeselo a otra dueña.")
		case u.Kind != "person":
			return invalid("Solo una persona puede ser colaboradora externa.")
		case old == string(authz.RoleOwner):
			return conflict("@%s es dueña: cámbiale antes el rol.", u.Handle)
		}
		if err := refuseDirectoryOrgMember(ctx, q, org.ID, userID); err != nil {
			return err
		}
		rows, err := q.ListProjectAccessOfUser(ctx, &userID)
		if err != nil {
			return err
		}
		direct, team := map[uuid.UUID]authz.Role{}, map[uuid.UUID]authz.Role{}
		all := map[uuid.UUID]bool{}
		for _, r := range rows {
			if r.OrgSlug != org.Slug {
				continue
			}
			into := team
			if r.Via == "directo" {
				into = direct
			}
			if role := authz.Role(r.Role); role.Rank() > into[r.ProjectID].Rank() {
				into[r.ProjectID] = role
			}
			all[r.ProjectID] = true
		}
		if len(all) == 0 {
			return conflict("@%s no tiene acceso dado en ningún proyecto, así que no le quedaría nada: si es lo que quieres, quítala.", u.Handle)
		}
		kept = len(all)
		by := c.Actor.ID
		if cut, err = expel(ctx, q, Cut{User: userID, By: &by, Org: &org.ID, Reason: reason, KeepDirectRoles: true}); err != nil {
			return err
		}
		n, err := annulUnclaimed(ctx, q, org.ID, u)
		if err != nil {
			return err
		}
		cut.Invitations += n
		for project, role := range team {
			if role.Rank() <= direct[project].Rank() {
				continue
			}
			if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: project, UserID: &userID, Role: string(role), CreatedBy: &by}); err != nil {
				return err
			}
		}
		if err := q.SetOrgLeftBySelf(ctx, store.SetOrgLeftBySelfParams{OrgID: org.ID, UserID: userID, Departed: false}); err != nil {
			return err
		}
		if cut.tells(false, false) {
			err = noticeCut(ctx, q, org, u.Handle, false, false, cut)
		} else {
			err = tellOrgRemoved(ctx, q, c, org, u, true)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberToOutside, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{"rol": old, "proyectos": kept})}.By(c.Actor))
	})
	if err != nil {
		return 0, err
	}
	s.NotifyRevokedRunners(ctx, cut.Runners, reason)
	return kept, nil
}
