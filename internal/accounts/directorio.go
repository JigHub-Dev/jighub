package accounts

// En un equipo que llena el directorio (SCIM) manda el directorio: a quien puso él no lo quitan la web ni la API, porque lo
// volvería a poner. Para cortar ya y que dure, una dueña lo veta en la organización: sale de ella y no vuelve a entrar, por
// ningún camino, hasta que se quite el veto (org_blocks, el mismo de la moderación).

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const vetoReason = "veto en la organización"

// ErrDirectoryMember contesta a quien quiere quitar de un equipo a alguien que puso el directorio.
var ErrDirectoryMember = &Error{Kind: KindConflict, Msg: "Lo gestiona el directorio de tu empresa; quítala allí. Para cortarle el acceso ya, un dueño puede vetarla en la organización."}

// ErrOrgVetoed contesta a quien quiere que entre en la organización una cuenta vetada, o a ella misma.
var ErrOrgVetoed = &Error{Kind: KindForbidden, Msg: "Esta cuenta está vetada en la organización: para volver, un dueño tiene que quitar el veto."}

// RefuseVetoed falla si la organización vetó a alguna de ids (la cuenta y, si es un agente, quien responde por él). La
// transacción tiene el contexto de la organización y el cerrojo con el que se pone el veto.
func RefuseVetoed(ctx context.Context, q *store.Queries, org uuid.UUID, ids ...uuid.UUID) error {
	_, err := q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: org, Roots: ids})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrOrgVetoed
}

// asVetoed traduce el rechazo de la base (disparador jighub_vetada) a ErrOrgVetoed.
func asVetoed(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.ConstraintName == "jighub_vetada" {
		return ErrOrgVetoed
	}
	return err
}

// CutVetoed quita a una cuenta de fuera que se veta lo que ya tenía en la organización (roles en proyectos, tokens, máquinas
// y lo de sus agentes), con el mismo corte que al sacar a un miembro. by es quien veta. La transacción tiene el contexto y el
// cerrojo de la organización. Devuelve los runners revocados, que hay que avisar a jigd cuando esté hecha.
func CutVetoed(ctx context.Context, q *store.Queries, org store.Organization, user, by uuid.UUID) ([]uuid.UUID, error) {
	u, err := q.GetUser(ctx, user)
	if err != nil {
		return nil, err
	}
	cut, err := RevokeAccess(ctx, q, Cut{User: user, By: &by, Org: &org.ID, Reason: vetoReason})
	if err != nil {
		return nil, err
	}
	return cut.Runners, noticeCut(ctx, q, org, u.Handle, false, false, cut)
}

// refuseDirectoryMember falla si a user lo puso en el equipo el directorio y este lo sigue llenando. Sin token SCIM vivo ya
// no hay directorio que mande.
func refuseDirectoryMember(ctx context.Context, q *store.Queries, org, team, user uuid.UUID) error {
	put, err := q.TeamMemberFromDirectory(ctx, store.TeamMemberFromDirectoryParams{TeamID: team, UserID: user})
	if err != nil || !put {
		return err
	}
	fed, err := providerFills(ctx, q, org, team)
	if err != nil || !fed {
		return err
	}
	return ErrDirectoryMember
}

// refuseDirectoryOrgMember es lo mismo para la organización entera: con un token SCIM vivo, a quien el directorio da por
// activo lo volvería a sumar.
func refuseDirectoryOrgMember(ctx context.Context, q *store.Queries, org, user uuid.UUID) error {
	active, err := q.OrgMemberActiveInDirectory(ctx, store.OrgMemberActiveInDirectoryParams{OrgID: org, UserID: user})
	if err != nil || !active {
		return err
	}
	tokens, err := q.CountActiveScimTokens(ctx, org)
	if err != nil || tokens == 0 {
		return err
	}
	return ErrDirectoryMember
}

// VetoMember saca a una persona de la organización y la veta, las dos cosas o ninguna. Lo hace una persona dueña. reason lo
// lee la persona vetada.
func (s *Service) VetoMember(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID, reason string) error {
	if !c.Actor.IsHuman() {
		return forbidden("Los vetos los ponen personas.")
	}
	if err := s.must(ctx, c, authz.OrgSettings, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	if err := s.must(ctx, c, authz.OrgMembersManage, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return invalid("Escribe el motivo: la persona lo va a leer.")
	}
	if len([]rune(reason)) > 500 {
		return invalid("El motivo admite hasta 500 caracteres.")
	}
	if userID == c.Actor.ID {
		return invalid("No puedes vetarte.")
	}
	var cut CutDone
	can := s.allowed(c, authz.OrgSettings, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		u, err := q.GetUser(ctx, userID)
		if err != nil {
			return notFound("Esa cuenta no existe.")
		}
		if u.Kind == "agent" {
			return invalid("El veto es para personas: a un agente se le quita.")
		}
		old, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return notFound("@%s no es de la organización.", u.Handle)
		}
		if old == string(authz.RoleOwner) {
			return conflict("@%s es dueña de la organización: cámbiale el rol antes de vetarla.", u.Handle)
		}
		by := c.Actor.ID
		if cut, err = expel(ctx, q, Cut{User: userID, By: &by, Org: &org.ID, Reason: vetoReason}); err != nil {
			return err
		}
		n, err := annulUnclaimed(ctx, q, org.ID, u)
		if err != nil {
			return err
		}
		cut.Invitations += n
		if err := q.SetOrgLeftBySelf(ctx, store.SetOrgLeftBySelfParams{OrgID: org.ID, UserID: userID, Departed: false}); err != nil {
			return err
		}
		if err := q.BlockInOrg(ctx, store.BlockInOrgParams{OrgID: org.ID, UserID: userID, Reason: reason, CreatedBy: &by}); err != nil {
			return err
		}
		if err := noticeCut(ctx, q, org, u.Handle, false, false, cut); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MemberRemoved, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{"rol": old, "veto": true})}.By(c.Actor))
	})
	if err == nil {
		s.NotifyRevokedRunners(ctx, cut.Runners, vetoReason)
	}
	return err
}
