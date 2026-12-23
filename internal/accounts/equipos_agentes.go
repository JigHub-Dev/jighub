package accounts

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un agente no gana ni da poder: un equipo da accesos, así que a quién entra lo decide una persona. Un agente pide que se
// sume a alguien (una petición de equipo de las de siempre, con quién la pidió) y la acepta una persona; quita, o retira,
// solo lo que pidió él.

const (
	// MaxTeamAsksPending son las peticiones sin contestar que una cuenta puede tener abiertas para otras en una organización.
	MaxTeamAsksPending = 30
	// MaxTeamAsksPerDay son las que puede hacer para otras en un día, contando las anuladas y las contestadas.
	MaxTeamAsksPerDay = 60
)

var (
	errAgentNoAdd    = forbidden("Un agente no suma a nadie a un equipo, porque un equipo da accesos: pide que se sume y lo acepta una persona.")
	errAgentNoAccept = forbidden("Un agente no acepta peticiones de equipo: lo hace una persona.")
	errAgentNotMine  = forbidden("Un agente solo quita o retira lo que pidió él: lo demás lo hace una persona.")
)

// TeamAsk es una petición de sumar a alguien recién apuntada por otra cuenta.
type TeamAsk struct {
	By   authz.Actor
	To   store.User
	Org  store.Organization
	Team store.Team
}

// RequestTeamMember apunta que quien llama pide que handle entre en el equipo. No suma a nadie: la petición espera a que la
// acepte una persona que administra los equipos o mantiene ese, con las reglas de siempre.
func (s *Service) RequestTeamMember(ctx context.Context, c Caller, org store.Organization, teamID uuid.UUID, handle string) error {
	can, _, err := s.teamMembersPermit(ctx, c, org, teamID)
	if err != nil {
		return err
	}
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return err
	}
	var team store.Team
	err = s.locked(ctx, org.ID, can, receivers(u), func(ctx context.Context, q *store.Queries) (err error) {
		if team, err = teamOf(ctx, q, org.ID, teamID); err != nil {
			return err
		}
		if _, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); errors.Is(err, pgx.ErrNoRows) {
			return invalid("@%s no es de la organización: súmalo primero como miembro.", u.Handle)
		} else if err != nil {
			return err
		}
		if err := stillEnabled(ctx, q, u.ID); err != nil {
			return err
		}
		if in, err := q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: teamID, UserID: u.ID}); err != nil {
			return err
		} else if in {
			return conflict("@%s ya está en ese equipo.", u.Handle)
		}
		if fed, err := providerFills(ctx, q, org.ID, teamID); err != nil {
			return err
		} else if fed {
			return errTeamFedNoChange
		}
		if _, err := q.GetPendingTeamJoinRequest(ctx, store.GetPendingTeamJoinRequestParams{TeamID: teamID, UserID: u.ID}); err == nil {
			return conflict("Ya hay una petición pendiente para que @%s entre en ese equipo.", u.Handle)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		by := c.Actor.ID
		n, err := q.CountTeamAsksBy(ctx, store.CountTeamAsksByParams{OrgID: org.ID, RequestedBy: by})
		if err != nil {
			return err
		}
		if n.Pending >= MaxTeamAsksPending {
			return invalid("Tienes %d peticiones de equipo sin contestar, que es el tope: retira alguna o espera la respuesta.", n.Pending)
		}
		if n.Today >= MaxTeamAsksPerDay {
			oldest, err := q.OldestTeamAskBySince(ctx, store.OldestTeamAskBySinceParams{OrgID: org.ID, RequestedBy: by})
			if err != nil {
				return err
			}
			return dayLimit(oldest.Time, s.now(), "Llegaste al máximo de %d peticiones para sumar gente a equipos en 24 horas (cuentan las retiradas y las contestadas).", MaxTeamAsksPerDay)
		}
		if _, err := q.CreateTeamMemberRequest(ctx, store.CreateTeamMemberRequestParams{OrgID: org.ID, TeamID: teamID, UserID: u.ID, RequestedBy: by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamJoinRequested, ResourceKind: "team", ResourceID: team.Slug, IP: c.IP,
			Detail: map[string]any{"usuario": u.Handle, "pedido_por": c.Actor.Handle}}.By(c.Actor))
	})
	if err == nil && s.OnTeamAsked != nil {
		s.OnTeamAsked(ctx, TeamAsk{By: c.Actor, To: u, Org: org, Team: team})
	}
	return err
}

// askedBy dice si la petición la hizo esa cuenta para otra.
func askedBy(req store.TeamJoinRequest, who uuid.UUID) bool {
	return req.RequestedBy != nil && *req.RequestedBy == who
}

// agentRemoval es lo que un agente puede quitar, con el cerrojo ya tomado. withdrawn: había una petición suya esperando y
// queda retirada; no hay a quién sacar. Sin error y sin withdrawn: es un miembro que entró por una petición suya.
func agentRemoval(ctx context.Context, q *store.Queries, c Caller, org store.Organization, t store.Team, userID uuid.UUID) (withdrawn bool, err error) {
	req, err := q.GetPendingTeamJoinRequest(ctx, store.GetPendingTeamJoinRequestParams{TeamID: t.ID, UserID: userID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return false, err
	case askedBy(req, c.Actor.ID):
		if _, err := q.CloseTeamJoinRequest(ctx, store.CloseTeamJoinRequestParams{Status: "anulada", ID: req.ID}); err != nil {
			return false, err
		}
		return true, audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.TeamJoinCancelled, ResourceKind: "team", ResourceID: t.Slug, IP: c.IP,
			Detail: map[string]any{"usuario_id": userID}}.By(c.Actor))
	}
	mine, err := q.TeamMemberAskedBy(ctx, store.TeamMemberAskedByParams{TeamID: t.ID, UserID: userID, RequestedBy: c.Actor.ID})
	if err != nil {
		return false, err
	}
	if !mine {
		return false, errAgentNotMine
	}
	return false, nil
}
