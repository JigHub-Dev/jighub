package web

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// isMember es la única regla de quién ve el trabajo sin terminar de un proyecto (enjambre con carpetas, tareas y rutas, cola de
// land, aprobaciones de zona y sus avisos): los miembros. Tener sesión no basta; quien no es miembro ve lo mismo que un anónimo.
func (s *Server) isMember(ctx context.Context, p store.Project, u *store.User) bool {
	return u != nil && s.authz.Member(ctx, actorOf(u), authz.ProjectRes(p))
}
