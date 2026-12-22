package webhooks

// Otras salidas hacia direcciones que escribe la gente (el envío continuo de la auditoría) usan las mismas reglas de
// dirección, el mismo tope de tiempo y los mismos textos de error que las entregas.

// RequestTimeout es lo más que se espera a un destino.
const RequestTimeout = requestTimeout

// CheckURL comprueba una dirección de destino: https y pública, salvo que la instalación permita la red privada.
func CheckURL(raw string, allowPrivate bool) error {
	return (&deliverClient{allowPrivate: allowPrivate}).checkURL(raw)
}

// PublicError es lo que ve la persona cuando una petición no sale: un texto fijo, sin direcciones ni nombres internos.
func PublicError(err error) string { return cleanErr(err) }
