package vcuentas

import (
	"context"
	"net/url"

	"jighub/internal/llevar"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// LlevarVM es la página que dice adónde puede ir un cambio y lo lleva.
type LlevarVM struct {
	vbase.Page
	Tx, RevertedBy                 uint64
	Motive                         string // el de @N
	Base                           string // «/organización/proyecto»
	Action, CancelHref, TrunksHref string
	Targets                        []llevar.Target
	Without                        []llevar.Version
	Selected                       llevar.Target   // Trunk vacío: todavía no se eligió
	Preview                        *llevar.Preview // nil: sin elegir, o no se pudo ensayar
	Reason, Alert                  string
	Key                            string // identifica este envío: repetido, jig contesta lo de la primera vez
	Blocked                        string // un freno no deja entrar cambios ahora
	Steps                          string // las órdenes para resolver un choque desde una máquina
}

func (vm LlevarVM) choose(trunk string) string {
	return vm.Action + "?destino=" + url.QueryEscape(trunk)
}

func (vm LlevarVM) On(trunk string, tx uint64) string {
	return ui.TrunkChangeHref(vm.Base, trunk, tx)
}

func versionLabel(ctx context.Context, v llevar.Version) string {
	if v.Draft {
		return textos.CuentasConectarEnPreparacion.T(ctx, v.Tag)
	}
	return v.Tag
}
