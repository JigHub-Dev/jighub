package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/miembros"
	"jighub/internal/quota"
	"jighub/internal/retencion"
	"jighub/internal/store"
)

// Devolver a quien se quitó de la organización con el acceso que tenía: rol, equipos (y si los mantenía) y accesos directos
// sin fecha. No vuelven los roles propios, los accesos con caducidad, los tokens ni los agentes. Es dar acceso: solo una
// dueña con su sesión en la web. En la nube vuelve por invitación y todo se repone cuando la acepta.

// FormerMemberDays es cuánto se guarda con qué acceso estaba. Lo vencido lo borra el mantenimiento (internal/retencion).
const FormerMemberDays = retencion.DiasAntiguosMiembros

type formerTeam struct {
	ID         uuid.UUID `json:"equipo"`
	Maintainer bool      `json:"mantiene,omitempty"`
}

type formerProject struct {
	ID   uuid.UUID `json:"proyecto"`
	Role string    `json:"rol"`
}

func formerSince(now time.Time) pgtype.Timestamptz {
	return ts(now.AddDate(0, 0, -FormerMemberDays))
}

// rememberMember guarda lo que la persona tiene, antes de quitárselo.
func (s *Service) rememberMember(ctx context.Context, q *store.Queries, org store.Organization, user uuid.UUID, role string, by uuid.UUID) error {
	ids, err := q.ListTeamIDsOfMember(ctx, store.ListTeamIDsOfMemberParams{OrgID: org.ID, UserID: user})
	if err != nil {
		return err
	}
	teams := []formerTeam{}
	for _, id := range ids {
		m, err := q.IsTeamMaintainer(ctx, store.IsTeamMaintainerParams{TeamID: id, OrgID: org.ID, UserID: user})
		if err != nil {
			return err
		}
		teams = append(teams, formerTeam{ID: id, Maintainer: m})
	}
	rows, err := q.ListProjectAccessOfUser(ctx, &user)
	if err != nil {
		return err
	}
	projects := []formerProject{}
	for _, r := range rows {
		if r.OrgSlug == org.Slug && r.Via == "directo" && !r.ExpiresAt.Valid {
			projects = append(projects, formerProject{ID: r.ProjectID, Role: r.Role})
		}
	}
	t, err := json.Marshal(teams)
	if err != nil {
		return err
	}
	p, err := json.Marshal(projects)
	if err != nil {
		return err
	}
	if err := q.PurgeFormerMembers(ctx, store.PurgeFormerMembersParams{OrgID: org.ID, Since: formerSince(s.now())}); err != nil {
		return err
	}
	return q.SaveFormerMember(ctx, store.SaveFormerMemberParams{OrgID: org.ID, UserID: user, Role: role, Teams: t, Projects: p, RemovedBy: &by})
}

// FormerMembers es la lista de a quién se puede devolver.
func (s *Service) FormerMembers(ctx context.Context, c Caller, org store.Organization) (rows []store.ListFormerMembersRow, err error) {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	err = s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) (err error) {
		rows, err = q.ListFormerMembers(ctx, store.ListFormerMembersParams{OrgID: org.ID, Since: formerSince(s.now())})
		return err
	})
	return rows, err
}

// RestoreMember devuelve a una persona con lo que tenía. invited: falta que acepte la invitación.
func (s *Service) RestoreMember(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID) (invited bool, err error) {
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return false, err
	}
	if !c.Actor.IsHuman() {
		return false, forbidden("Devolver a alguien es dar acceso: lo hace una persona.")
	}
	gone := notFound("No hay nada guardado de esa cuenta: súmala como a cualquier miembro.")
	u, err := s.q.GetUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DeletedAt.Valid {
		return false, gone
	}
	if err != nil {
		return false, err
	}
	if u.DisabledAt.Valid {
		return false, invalid("Esa cuenta está desactivada.")
	}
	can := s.allowed(c, authz.OrgMembersManage, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) error {
		invited = false
		if err := stillEnabled(ctx, q, u.ID); err != nil {
			return err
		}
		f, err := q.GetFormerMember(ctx, store.GetFormerMemberParams{OrgID: org.ID, UserID: u.ID, Since: formerSince(s.now())})
		if errors.Is(err, pgx.ErrNoRows) {
			return gone
		}
		if err != nil {
			return err
		}
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err == nil {
			return conflict("@%s ya es de la organización.", u.Handle)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := RefuseVetoed(ctx, q, org.ID, u.ID); err != nil {
			return err
		}
		if err := s.Quota.Check(ctx, q, org.ID, quota.Members, 1); err != nil {
			return AsQuotaError(err)
		}
		role := authz.Role(f.Role)
		by := c.Actor.ID
		if ask, err := s.mustAccept(ctx, q, c, org.ID, u); err != nil {
			return err
		} else if ask {
			inv, _, err := s.invite(ctx, q, newInvite{org: org.ID, user: u, role: role, by: &by, unlimited: c.Actor.Admin})
			if err != nil {
				return err
			}
			invited = true
			if err := q.MarkFormerMemberRestore(ctx, store.MarkFormerMemberRestoreParams{OrgID: org.ID, UserID: u.ID, RestoreBy: &by}); err != nil {
				return err
			}
			return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.InvitationCreated, ResourceKind: "invitation", ResourceID: inv.ID.String(), IP: c.IP,
				Detail: map[string]any{"usuario": u.Handle, "rol": role, "restituir": true}}.By(c.Actor))
		}
		granted := role
		if offerOwner(c, u.ID, role) { // entra sin el cargo y lo acepta después
			granted = authz.RoleMaintainer
		}
		if err := miembros.Poner(ctx, q, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(granted)}); err != nil {
			return err
		}
		if c.Actor.Admin {
			if err := q.MarkOrgMemberByAdmin(ctx, store.MarkOrgMemberByAdminParams{OrgID: org.ID, UserID: u.ID}); err != nil {
				return err
			}
		}
		if granted != role {
			if err := q.OfferOrgOwnership(ctx, store.OfferOrgOwnershipParams{OrgID: org.ID, UserID: u.ID, OfferedBy: by}); err != nil {
				return err
			}
		}
		if err := restoreAccess(ctx, q, c.Actor, c.IP, org, u, f); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberAdded, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"rol": granted, "propuesto": role, "restituido": true}}.By(c.Actor))
	})
	QuotaRejected(ctx, s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
	return invited, err
}

// restoreAccess repone equipos y accesos directos y olvida lo guardado. Lo que ya no existe, lo que ahora llena el proveedor
// de identidad y lo que queda por encima de quien lo devuelve se salta.
func restoreAccess(ctx context.Context, q *store.Queries, actor authz.Actor, ip string, org store.Organization, u store.User, f store.OrgFormerMember) error {
	var teams []formerTeam
	var projects []formerProject
	if err := json.Unmarshal(f.Teams, &teams); err != nil {
		return err
	}
	if err := json.Unmarshal(f.Projects, &projects); err != nil {
		return err
	}
	for _, ft := range teams {
		t, err := q.GetTeam(ctx, ft.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && t.OrgID != org.ID {
			continue
		}
		if err != nil {
			return err
		}
		if fed, err := providerFills(ctx, q, org.ID, t.ID); err != nil {
			return err
		} else if fed {
			continue
		}
		if err := teamWithinReach(ctx, q, actor, t.ID); errors.Is(err, errTeamAbove) {
			continue
		} else if err != nil {
			return err
		}
		if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: t.ID, OrgID: org.ID, UserID: u.ID}); err != nil {
			return err
		}
		if ft.Maintainer {
			if _, err := q.SetTeamMaintainer(ctx, store.SetTeamMaintainerParams{TeamID: t.ID, UserID: u.ID, Maintainer: true}); err != nil {
				return err
			}
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamMemberAdded, ResourceKind: "team", ResourceID: t.Slug, IP: ip,
			Detail: map[string]any{"usuario": u.Handle, "restituido": true}}.By(actor)); err != nil {
			return err
		}
	}
	for _, fp := range projects {
		p, err := q.GetProjectByID(ctx, fp.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && p.OrgID != org.ID {
			continue
		}
		if err != nil {
			return err
		}
		by := actor.ID
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: fp.Role, CreatedBy: &by}); err != nil {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ProjectRoleSet, ResourceKind: "project", ResourceID: p.Slug, IP: ip,
			Detail: map[string]any{"usuario": u.Handle, "rol": fp.Role, "restituido": true}}.By(actor)); err != nil {
			return err
		}
	}
	return q.DeleteFormerMember(ctx, store.DeleteFormerMemberParams{OrgID: org.ID, UserID: u.ID})
}

// restoreOnAccept repone lo guardado al aceptar la invitación con la que alguien devolvía a esta persona. Si la invitación es
// de otra, no se repone nada.
func (s *Service) restoreOnAccept(ctx context.Context, q *store.Queries, ip string, org store.Organization, u store.User, invitedBy *uuid.UUID) error {
	f, err := q.GetFormerMember(ctx, store.GetFormerMemberParams{OrgID: org.ID, UserID: u.ID, Since: formerSince(s.now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if f.RestoreBy == nil || invitedBy == nil || *f.RestoreBy != *invitedBy {
		return q.DeleteFormerMember(ctx, store.DeleteFormerMemberParams{OrgID: org.ID, UserID: u.ID})
	}
	by, err := q.GetUser(ctx, *invitedBy)
	if err != nil {
		return err
	}
	return restoreAccess(ctx, q, authz.ActorOf(by), ip, org, u, f)
}
