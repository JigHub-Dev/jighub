package onboarding

import (
	"context"

	"jighub/internal/textos"
)

// Lo que se dice donde irían las órdenes de jig cuando la instalación no tiene su dirección para la red (config.JigdRemoteURL):
// a quien la administra, el ajuste que falta; a los demás, que lo pidan. NoJigAddressAny es para lo que lee cualquiera.
const (
	NoJigAddressAdmin  = "Falta la dirección de jig para la red: pon el ajuste JIGHUB_JIGD_PUBLIC_URL con su https, sin ruta (en compose, JIGD_PUBLIC_URL del .env)." // idioma: no (la API y la ayuda; la web usa NoJigAddressIn)
	NoJigAddressMember = "Falta la dirección de jig para la red: pídesela a quien administra la instalación."                                                         // idioma: no (la API y la ayuda; la web usa NoJigAddressIn)
	NoJigAddressAny    = "Falta la dirección de jig para la red: pídesela a quien administra la instalación (es el ajuste JIGHUB_JIGD_PUBLIC_URL)."                   // idioma: no (la API y la ayuda; la web usa NoJigAddressIn)
)

// NoJigAddress es la frase para quien está mirando.
func NoJigAddress(admin bool) string {
	if admin {
		return NoJigAddressAdmin
	}
	return NoJigAddressMember
}

// NoJigAddressIn es NoJigAddress en el idioma de ctx.
func NoJigAddressIn(ctx context.Context, admin bool) string {
	if admin {
		return textos.EntregaESinDireccionAdmin.T(ctx)
	}
	return textos.EntregaESinDireccionMiembro.T(ctx)
}
