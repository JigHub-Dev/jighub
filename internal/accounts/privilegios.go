package accounts

// Privilegios de los miembros de una organización (internal/web/ayuda/reglas.md): quién crea proyectos y equipos, hasta
// qué visibilidad puede abrir un proyecto quien no es dueño, el permiso base y quién invita a gente de fuera. Crear proyectos y el permiso base los aplica
// authz; lo demás, aquí.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// MemberPrivilegesInput es lo que se fija. El valor cero es sin restricciones.
type MemberPrivilegesInput struct {
	OwnersCreateProjects bool
	OwnersCreateTeams    bool
	// MaxVisibility es lo más abierto que deja un proyecto quien no es dueño: "" (sin tope), internal o private.
	MaxVisibility string
	// BaseRole es lo más que da ser miembro en los proyectos internos y públicos: "" (su rol), reader o contributor.
	BaseRole string
	// OwnersInviteOutside: solo los dueños dan acceso a un proyecto a quien no es de la organización.
	OwnersInviteOutside bool
}

func memberPrivilegesDetail(p store.OrgMemberPrivilege) map[string]any {
	return map[string]any{"solo_dueños_crean_proyectos": p.OwnersCreateProjects, "solo_dueños_crean_equipos": p.OwnersCreateTeams,
		"visibilidad_máxima_de_los_miembros": p.MaxVisibility, "permiso_base": p.BaseRole,
		"solo_dueños_invitan_fuera": p.OwnersInviteOutside}
}

// SetMemberPrivileges fija los privilegios. Solo una persona dueña, con su sesión. No cambia nada de lo que ya existe.
func (s *Service) SetMemberPrivileges(ctx context.Context, c Caller, org store.Organization, in MemberPrivilegesInput) error {
	res := authz.OrgRes(org.ID)
	if err := s.must(ctx, c, authz.OrgSettings, res, &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := personOnly(c); err != nil {
		return err
	}
	switch in.MaxVisibility {
	case "", authz.VisInternal, authz.VisPrivate:
	default:
		return invalid("El tope de visibilidad de los miembros es internal, private o ninguno.")
	}
	switch authz.Role(in.BaseRole) {
	case authz.RoleNone, authz.RoleReader, authz.RoleContributor:
	default:
		return invalid("El permiso base es reader, contributor o ninguno.")
	}
	can := s.allowed(c, authz.OrgSettings, res, org.ID, "org", org.Slug)
	return s.locked(ctx, org.ID, can, []uuid.UUID{c.Actor.ID}, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.LockOrgForQuota(ctx, org.ID); err != nil { // nadie abre un proyecto mientras tanto
			return err
		}
		before, err := authz.PrivilegesOf(ctx, q, org.ID)
		if err != nil {
			return err
		}
		by := c.Actor.ID
		after, err := q.UpsertOrgMemberPrivileges(ctx, store.UpsertOrgMemberPrivilegesParams{OrgID: org.ID,
			OwnersCreateProjects: in.OwnersCreateProjects, OwnersCreateTeams: in.OwnersCreateTeams, MaxVisibility: in.MaxVisibility, BaseRole: in.BaseRole, OwnersInviteOutside: in.OwnersInviteOutside, UpdatedBy: &by})
		if err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgMemberPrivilegesChanged, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"antes": memberPrivilegesDetail(before), "después": memberPrivilegesDetail(after)}}.By(c.Actor))
	})
}

// memberTop es el tope de visibilidad que pesa sobre actor en org: "" si no hay o si cuenta como dueño.
func memberTop(ctx context.Context, q store.Querier, actor authz.Actor, org uuid.UUID) (string, error) {
	p, err := authz.PrivilegesOf(ctx, q, org)
	if err != nil || p.MaxVisibility == "" {
		return "", err
	}
	owner, err := authz.New(q).OwnerSide(ctx, actor, org)
	if err != nil || owner {
		return "", err
	}
	return p.MaxVisibility, nil
}

// CheckMemberVisibility rechaza que quien no es dueño deje un proyecto más abierto que lo que la organización permite. Se
// pregunta al crear y al abrir; cerrar siempre se puede.
func CheckMemberVisibility(ctx context.Context, q store.Querier, actor authz.Actor, org uuid.UUID, visibility string) error {
	top, err := memberTop(ctx, q, actor, org)
	if err != nil || top == "" || visibilityRank(visibility) <= visibilityRank(top) {
		return err
	}
	if top == authz.VisInternal {
		return forbidden("En esta organización solo sus dueños publican proyectos. Puedes dejarlo interno o privado.")
	}
	return forbidden("En esta organización solo sus dueños abren proyectos. Puedes dejarlo privado.")
}

// ClampMemberVisibility rebaja la visibilidad propuesta hasta el tope de quien actúa. Para lo que nadie pidió expresamente.
func ClampMemberVisibility(ctx context.Context, q store.Querier, actor authz.Actor, org uuid.UUID, visibility string) (string, error) {
	top, err := memberTop(ctx, q, actor, org)
	if err != nil || top == "" || visibilityRank(visibility) <= visibilityRank(top) {
		return visibility, err
	}
	return top, nil
}

// errOutsideOwnersOnly es la negativa de «solo los dueños invitan a gente de fuera».
var errOutsideOwnersOnly = forbidden("En esta organización solo sus dueños dan acceso a gente de fuera. Pídeselo a uno.")

// onlyOwnersInvite dice si la política está puesta y by no cuenta como dueño.
func onlyOwnersInvite(ctx context.Context, q store.Querier, by authz.Actor, org uuid.UUID) (bool, error) {
	p, err := authz.PrivilegesOf(ctx, q, org)
	if err != nil || !p.OwnersInviteOutside {
		return false, err
	}
	owner, err := authz.New(q).OwnerSide(ctx, by, org)
	return !owner, err
}

// insideOrg dice si u es de la organización: miembro, agente suyo o agente de un miembro.
func insideOrg(ctx context.Context, q store.Querier, org uuid.UUID, u store.User) (bool, error) {
	if u.IsInstanceAdmin || u.ResponsibleOrgID != nil && *u.ResponsibleOrgID == org {
		return true, nil
	}
	who := []uuid.UUID{u.ID}
	if u.ResponsibleUserID != nil {
		who = []uuid.UUID{*u.ResponsibleUserID} // un agente es de dentro si lo es quien responde por él
	}
	for _, id := range who {
		_, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

// outsideBlocked dice si la política impide que by dé acceso a u en la organización.
func outsideBlocked(ctx context.Context, q store.Querier, by authz.Actor, org uuid.UUID, u store.User) (bool, error) {
	only, err := onlyOwnersInvite(ctx, q, by, org)
	if err != nil || !only {
		return false, err
	}
	inside, err := insideOrg(ctx, q, org, u)
	return !inside, err
}

// outsideBlockedBy es outsideBlocked para lo que alguien dejó ofrecido (un enlace): se juzga a quien lo dejó, hoy.
func outsideBlockedBy(ctx context.Context, q store.Querier, by *uuid.UUID, org uuid.UUID, u store.User) (bool, error) {
	actor := authz.Anonymous()
	if by != nil {
		inviter, err := q.GetUser(ctx, *by)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err == nil && !inviter.DisabledAt.Valid {
			actor = authz.ActorOf(inviter)
		}
	}
	return outsideBlocked(ctx, q, actor, org, u)
}

// mayCreateTeam aplica «solo los dueños crean equipos».
func (s *Service) mayCreateTeam(ctx context.Context, c Caller, org store.Organization) error {
	ctx = rls.WithOrg(ctx, org.ID)
	p, err := authz.PrivilegesOf(ctx, s.q, org.ID)
	if err != nil || !p.OwnersCreateTeams {
		return err
	}
	owner, err := s.az.OwnerSide(ctx, c.Actor, org.ID)
	if err != nil || owner {
		return err
	}
	return forbidden("En esta organización solo sus dueños crean equipos.")
}
