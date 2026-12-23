package vbase

// FileOwners es lo que la cabecera de un archivo dice de sus responsables.
type FileOwners struct {
	Names string // «@ana, @acme/web»
	Rule  string // qué regla lo decidió
}
