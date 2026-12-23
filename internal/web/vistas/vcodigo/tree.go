package vcodigo

// Entry es un elemento de una carpeta del árbol.
type Entry struct {
	Name    string
	Path    string
	Dir     bool
	Symlink bool
	Size    int64
	LastTx  uint64 // el último @N que tocó la entrada (o algo dentro de ella)
	Files   int    // en una carpeta, cuántos archivos hay debajo
}
