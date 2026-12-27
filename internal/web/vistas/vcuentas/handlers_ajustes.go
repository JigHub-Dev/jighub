package vcuentas

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"slices"
	"strings"
)

// viasDeEntrada nombra, sin repetir, las cuentas externas vinculadas: «GitHub o Google».
func viasDeEntrada(ctx context.Context, ids []IdentityRow) string {
	var v []string
	for _, i := range ids {
		if !slices.Contains(v, i.Label) {
			v = append(v, i.Label)
		}
	}
	return strings.Join(v, " "+textos.CuentasEntrarO.T(ctx)+" ")
}

// SocialAskVM es la pantalla que ve quien llega a /entrar/{provider} por un enlace.
type SocialAskVM struct {
	vbase.AuthPage
	Provider vbase.ProviderLink
	Creates  bool // al volver puede crearse una cuenta
}
