package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
)

// OrgNetworksVM es la pestaña «Redes».
type OrgNetworksVM struct {
	vbase.OrgVM
	Text  string // los rangos guardados, uno por línea
	Count int
	Addr  string // la dirección de quien mira
}
