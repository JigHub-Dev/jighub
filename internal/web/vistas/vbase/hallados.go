package vbase

import (
	"context"

	"jighub/internal/textos"
	"jighub/internal/tokens"
)

const ExposedPath = "/ajustes/hallados"

// ExposedVM es la pantalla de secretos a la vista.
type ExposedVM struct {
	Page      Page
	Items     []tokens.Exposed
	Truncated bool // hay más de los que salen
}

// exposedKind dice qué es cada credencial.
func exposedKind(ctx context.Context, kind string) string {
	switch kind {
	case tokens.CredGrant:
		return textos.ProyectoVariosAutorizacion.T(ctx)
	case tokens.CredScim:
		return textos.ProyectoVariosTokenSCIM.T(ctx)
	case tokens.CredClientSecret:
		return textos.ProyectoVariosSecretoAplicacion.T(ctx)
	case tokens.CredInvite:
		return textos.ProyectoVariosEnlaceInvitacion.T(ctx)
	}
	return textos.ComunToken.T(ctx)
}

func exposedTitle(ctx context.Context, x tokens.Exposed) string {
	title := exposedKind(ctx, x.Kind)
	if x.Name != "" {
		title += textos.ProyectoVariosEntreComillas.T(ctx, x.Name)
	}
	if x.Holder != "" {
		title += textos.ProyectoVariosDeQuien.T(ctx, x.Holder)
	}
	return title
}
