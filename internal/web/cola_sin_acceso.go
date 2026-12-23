package web

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// queueAccess dice si una cuenta todavía puede leer el proyecto y si puede trabajar en él, que pide un rol: el piso de lector
// de un proyecto público no basta. Si no se puede saber, o la cuenta solo está en pausa, cuenta que sí.
func (s *Server) queueAccess(ctx context.Context, userID, projectID uuid.UUID) (reads, works bool) {
	ctx = authz.WithoutOrigin(authz.WithoutSession(ctx)) // se pregunta por otra cuenta
	u, err := s.q.GetUser(ctx, userID)
	if err != nil || u.PausedAt.Valid {
		return true, true
	}
	p, err := s.q.ProjectByID(ctx, projectID)
	if err != nil {
		return true, true
	}
	actor, res := authz.ActorOf(u), authz.ProjectRes(p)
	d, err := s.authz.Decide(ctx, actor, authz.ProjectRead, res)
	if err != nil {
		return true, true
	}
	if !d.Allowed {
		return false, false
	}
	has, err := s.authz.HasRole(ctx, actor, res)
	return true, err != nil || has
}
