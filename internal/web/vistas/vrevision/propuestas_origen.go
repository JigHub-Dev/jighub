package vrevision

import (
	"github.com/a-h/templ"
	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

// propOrigenTx son los atributos de un @N del proyecto de origen. El @0 es el proyecto vacío: sin cambio que abrir, no enlaza.
func propOrigenTx(o *vbase.PropOrigin, tx uint64) templ.Attributes {
	if tx == 0 {
		return nil
	}
	href := vbase.TxHref(o.Base, tx)
	if o.Trunk != "" { // el @N es de ese tronco: /ir lo resuelve
		href = o.Base + "/ir?ref=" + vbase.Qs(jigd.Ref(o.Trunk, tx))
	}
	return templ.Attributes{"href": templ.SafeURL(href), "aria-label": jigd.Ref(o.Trunk, tx) + " de " + o.Name}
}
