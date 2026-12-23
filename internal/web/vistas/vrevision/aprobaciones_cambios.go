package vrevision

import (
	"jighub/internal/web/vistas/vbase"
	"net/url"
)

// HeldVM es la pantalla de los cambios de una retención.
type HeldVM struct {
	vbase.Page
	ID, Trunk              string
	Motive, Agent, Task    string
	Why                    []string
	State                  string
	Supported              bool // false: el jigd no da el contenido
	Files                  []HeldFile
	Added, Removed, Hidden int
	One                    string // el archivo pedido, si se pidió uno
}

// HeldFile es un archivo del cambio retenido.
type HeldFile struct {
	Path, OldPath, Op string
	Added, Removed    int
	Similarity        int  // % en común de un renombre; 0 si no lo es
	Uncounted         bool // jig no contó líneas: no se enseña «+N −N»
	Lines             []vbase.DiffLine
	Cut               int    // líneas que no se pintan
	Note              string // por qué no hay texto
	Alone             string // la página con solo este archivo, si aquí va sin texto
}

func HeldHref(base, trunk, id string) string {
	href := base + "/aprobaciones/" + id + "/cambios"
	if trunk != "" {
		href += "?destino=" + url.QueryEscape(trunk)
	}
	return href
}
