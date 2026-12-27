package vbase

import (
	"context"
	"strings"

	"jighub/internal/textos"
)

// PluralPersonasIn es «1 persona» o «n personas» en el idioma de ctx.
func PluralPersonasIn(ctx context.Context, n int) string {
	return textos.CuentasEntrarPersonas.T(ctx, n)
}

func Capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
