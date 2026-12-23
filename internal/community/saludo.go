package community

// El saludo a quien contribuye por primera vez: un archivo del tronco que el proyecto (o el `perfil` de su organización)
// escribe, y que jighub enseña a quien todavía no escribió ni propuso nada aquí (docs/COMUNIDAD-WEB.md).

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// WelcomeFile es la ruta del saludo.
const WelcomeFile = ".jighub/bienvenida.md"

// Newcomer dice si viewer es nuevo en el proyecto p: no lo mantiene, no es miembro, no ha colaborado y no escribió ni
// propuso nada. Con kind y key, lo que escribió en ese sujeto (la página que está mirando) no cuenta si es lo primero.
func (s *Service) Newcomer(ctx context.Context, viewer authz.Actor, p store.Project, kind, key string) (bool, error) {
	if viewer.IsAnonymous() {
		return false, nil
	}
	rel, err := s.RelationsOf(ctx, viewer, p, kind, key, []uuid.UUID{viewer.ID})
	if err != nil {
		return false, err
	}
	return rel.newcomer(viewer.ID), nil
}

func (r *Relations) newcomer(id uuid.UUID) bool {
	if r.held[id] != RelNone {
		return false
	}
	first, wrote := r.first[id]
	return !wrote || (first.kind == r.kind && first.key == r.key)
}
