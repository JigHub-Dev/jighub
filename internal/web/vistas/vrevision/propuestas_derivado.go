package vrevision

// propForkValue es lo que manda el desplegable: el derivado y, si no es `principal`, su tronco (un nombre de tronco no lleva «:»).
func PropForkValue(fork, trunk string) string {
	if trunk == "" {
		return fork
	}
	return fork + ":" + trunk
}
