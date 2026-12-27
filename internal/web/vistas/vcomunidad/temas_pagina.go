package vcomunidad

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// TopicsVM es el dato de /temas.
type TopicsVM struct {
	vbase.Page
	Topics    []community.TopicInfo
	CanFollow bool
	Followed  map[string]bool
}

// topicFacts es la línea de un tema.
func topicFacts(ctx context.Context, t community.TopicInfo) string {
	out := textos.ComunidadGenteTemaLinea.T(ctx, textos.ComunidadGenteProyectosN.T(ctx, t.Projects), textos.ComunidadGenteOrganizacionesN.T(ctx, t.Organizations))
	if t.Moving > 0 {
		out += ", " + textos.ComunidadGenteSeMueven.T(ctx, t.Moving)
	}
	return out
}
