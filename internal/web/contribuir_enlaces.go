package web

// Lo que un proyecto pide, a la vista donde se abre un issue: su guía, su código de conducta, dónde pedir ayuda y cómo avisar
// en privado de un fallo de seguridad. Son los mismos archivos de comunidad de «Cómo contribuir», con la misma herencia del proyecto `perfil`.

import (
	"context"

	"jighub/internal/store"
)

// ContribLinks son los enlaces que acompañan al formulario de un issue. Lo que el proyecto no tiene queda vacío.
type ContribLinks struct {
	Guide   string // la guía para contribuir
	Conduct string // el código de conducta
	Support string // dónde pedir ayuda (SUPPORT.md)
	Report  string // el formulario privado de fallos de seguridad; vacío para quien no puede usarlo (un agente)
}

// contribLinks arma los enlaces para quien mira. Solo lee el índice de rutas: no pide nada a jigd ni convierte markdown.
func (s *Server) contribLinks(ctx context.Context, ref ProjectRef, u *store.User) ContribLinks {
	var out ContribLinks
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
