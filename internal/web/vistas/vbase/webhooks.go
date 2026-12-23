package vbase

func HookURLHint(private bool) string {
	if private {
		return "Esta instalación también entrega a http y a redes privadas."
	}
	return "Debe ser https y pública: jighub no entrega a redes privadas."
}
