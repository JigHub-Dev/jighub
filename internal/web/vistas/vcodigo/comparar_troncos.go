package vcodigo

import (
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// CrossCompareVM es la página de comparar entre troncos.
type CrossCompareVM struct {
	vbase.Page
	Base                   string
	From, To               string // «v1@3», «@70»
	FromHref, ToHref       string // el código en cada punto
	NFiles, Added, Removed int
	Src, Whole             string
	View, ViewBefore       string // la página de cada archivo en el segundo punto y en el primero
	Patch, Diff            string // las descargas
	// History son los cambios de cada lado desde el punto común; nil si no se pudieron leer.
	History *trunks.Divergence
	De      map[string]vbase.DeLaPropuesta // de qué propuesta viene, por tronco y @N
}

// changeHref abre un cambio de la lista: el de principal en su página; el de otro tronco, como comparación.
func (vm CrossCompareVM) changeHref(c trunks.LineChange) string {
	if c.Trunk == trunks.Principal {
		return vbase.TxHref(vm.Base, c.Tx)
	}
	return ui.TrunkChangeHref(vm.Base, c.Trunk, c.Tx)
}
