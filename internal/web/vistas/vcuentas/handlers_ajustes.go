package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"slices"
	"strings"
)

// viasDeEntrada nombra, sin repetir, las cuentas externas vinculadas: «GitHub o Google».
func viasDeEntrada(ids []IdentityRow) string {
	var v []string
	for _, i := range ids {
		if !slices.Contains(v, i.Label) {
			v = append(v, i.Label)
		}
	}
	return strings.Join(v, " o ")
}

// SocialAskVM es la pantalla que ve quien llega a /entrar/{provider} por un enlace.
type SocialAskVM struct {
	vbase.AuthPage
	Provider vbase.ProviderLink
	Creates  bool // al volver puede crearse una cuenta
}
