package proposals

// El motivo que escribe quien aplica sugerencias. Es texto libre, y del motivo que pone jighub al cambio salen las reglas de quién
// puede aprobarlo (approvals.Editors, con expresiones ancladas al motivo entero): por eso nunca va ahí. Sobre el tronco va en las
// notas del cambio, que no se leen para la autoría; en una propuesta, detrás de lo que jighub dice en la nota de la versión.

import (
	"context"
	"strings"
	"unicode/utf8"

	"jighub/internal/campoerr"
	"jighub/internal/textos"
)

// MaxWhy es el largo máximo del motivo, en caracteres.
const MaxWhy = 500

type whyKey struct{}

// WithWhy lleva hasta ApplySuggestion y ApplySuggestionToChange el motivo que escribió quien aplica; vacío no añade nada.
func WithWhy(ctx context.Context, why string) context.Context {
	return context.WithValue(ctx, whyKey{}, why)
}

// whyOf es ese motivo en una sola línea.
func whyOf(ctx context.Context) (string, error) {
	raw, _ := ctx.Value(whyKey{}).(string)
	why := strings.Join(strings.Fields(raw), " ")
	if utf8.RuneCountInString(why) > MaxWhy {
		return "", campoerr.Con(diTexto1(textos.RevisionTroncoMotivoHasta, MaxWhy), campoerr.Dato{Field: "reason", Max: MaxWhy})
	}
	return why, nil
}
