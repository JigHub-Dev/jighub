package onboarding

// Lo que se dice donde irían las órdenes de jig cuando la instalación no tiene su dirección para la red (config.JigdRemoteURL):
// a quien la administra, el ajuste que falta; a los demás, que lo pidan. NoJigAddressAny es para lo que lee cualquiera.
const (
	NoJigAddressAdmin  = "Falta la dirección de jig para la red: pon el ajuste JIGHUB_JIGD_PUBLIC_URL con su https, sin ruta (en compose, JIGD_PUBLIC_URL del .env)."
	NoJigAddressMember = "Falta la dirección de jig para la red: pídesela a quien administra la instalación."
	NoJigAddressAny    = "Falta la dirección de jig para la red: pídesela a quien administra la instalación (es el ajuste JIGHUB_JIGD_PUBLIC_URL)."
)

// NoJigAddress es la frase para quien está mirando.
func NoJigAddress(admin bool) string {
	if admin {
		return NoJigAddressAdmin
	}
	return NoJigAddressMember
}
