package accounts

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Salir de un equipo por decisión propia: solo quita acceso, así que no pide administrar equipos. Lo hace cada persona con su
// sesión, o con un token en el que marcó salir de organizaciones (jh, API, MCP); un agente sigue como estaba
// (equipos_agentes.go). De un equipo que llena el proveedor no se sale a mano.

// leavesTeam dice si es alguien yéndose que, sin esto, no podría quitarse.
func (s *Service) leavesTeam(ctx context.Context, c Caller, org store.Organization, userID uuid.UUID) bool {
	return c.Actor.IsHuman() && userID == c.Actor.ID && !s.az.Can(ctx, c.Actor, teamPerm(c), authz.OrgRes(org.ID))
}

func (s *Service) leaveTeamPermit(ctx context.Context, c Caller, org store.Organization) (permit, error) {
	res := authz.OrgRes(org.ID)
	act := authz.OrgTeamParticipate
	if c.Actor.Token != nil {
		act = authz.OrgLeave
	}
	if err := s.must(ctx, c, act, res, &org.ID, "org", org.Slug); err != nil {
		return permit{}, err
	}
	return s.allowed(c, act, res, org.ID, "org", org.Slug), nil
}
