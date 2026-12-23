package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
)

// CompareProjectsVM es la página de comparar con otro proyecto.
type CompareProjectsVM struct {
	vbase.Page
	Ref vbase.ProjectRef
	// With, At y WithAt son lo escrito en el formulario.
	With, At, WithAt string
	// Trunk y WithTrunk son el tronco de cada lado; "" es principal.
	Trunk, WithTrunk string
	// Trunks y WithTrunks son los troncos de versión de cada lado, para sugerirlos.
	Trunks, WithTrunks []string
	Error              string
	// Ready: la comparación se hizo y lo de abajo vale.
	Ready                    bool
	Tx, WithTx               uint64
	WithHref                 string
	Added, Removed, Modified int
	Renamed, Edited          int
	// Others son los proyectos que quien mira puede leer, para elegir sin escribir.
	Others    []string
	Truncated []string
	Src       string
	// View es la página de un archivo de este lado, con {path}: el diff enlaza «Ver archivo».
	View     string
	SwapHref string
	// ProposeHref va si este proyecto es un derivado del otro y quien mira puede proponer desde él.
	ProposeHref string
}
