package web

// Lo que un proyecto pide, a la vista donde se abre un issue: su guía, su código de conducta, dónde pedir ayuda y cómo avisar
// en privado de un fallo de seguridad. Son los mismos archivos de comunidad de «Cómo contribuir», con la misma herencia del proyecto `perfil`.

import (
	"context"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// contribLinks arma los enlaces para quien mira. Solo lee el índice de rutas: no pide nada a jigd ni convierte markdown.
func (s *Server) contribLinks(ctx context.Context, ref vbase.ProjectRef, u *store.User) vcomunidad.ContribLinks {
	var out vcomunidad.ContribLinks
	for _, f := range cfileVMs(ref, s.communitySetOf(ctx, ref, u)) {
		if !f.Present {
			continue
		}
		switch f.Key {
		case "guia":
			out.Guide = f.Href
		case "conducta":
			out.Conduct = f.Href
		case "soporte":
			out.Support = f.Href
		}
	}
	if u != nil && u.Kind != "agent" {
		out.Report = secReportsBase(ref) + "/nuevo"
	}
	return out
}
