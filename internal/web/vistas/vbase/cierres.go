package vbase

import (
	"context"
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// closingLabel es lo que se enseña en lugar de la visibilidad mientras jig no confirma un cierre: nunca «privado» a secas de algo
// que en jig puede seguir abierto.
const ClosingLabel = "Privado en jighub; terminando de cerrarlo en jig" // idioma: no (se enseña con ClosingOr)

type ClosingKey struct{}

// closingOr da `label` (la visibilidad en palabras), o closingLabel si el proyecto está pendiente de cerrar en jig.
func ClosingOr(ctx context.Context, visibility, jigdProject, label string) string {
	if read, ok := ctx.Value(ClosingKey{}).(func() map[string]bool); ok && visibility != authz.VisPublic && read()[jigdProject] {
		return textos.RevisionAgentesCierrePendiente.T(ctx)
	}
	return label
}

// visLabel es la visibilidad de un proyecto en palabras.
func VisLabel(ctx context.Context, visibility, jigdProject string) string {
	return ClosingOr(ctx, visibility, jigdProject, authz.VisibilityLabelIn(ctx, visibility))
}
