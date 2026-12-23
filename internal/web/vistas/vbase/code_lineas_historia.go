package vbase

// LineHistory es la dirección de la historia de líneas de un archivo en este @N; le falta `?l=`.
func (l CodeLinks) LineHistory(p string) string {
	return l.Base + "/historia-lineas/" + RefSeg(l.Trunk, l.Tx) + "/" + EscPath(p)
}
