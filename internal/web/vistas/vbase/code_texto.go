package vbase

import (
	"net/url"
)

// TextHistory es la dirección de la búsqueda de un texto en la historia desde este @N.
func (l CodeLinks) TextHistory(q, ruta string) string {
	h := l.Base + "/quien-puso"
	if s := l.seg(); s != "" {
		h += "/" + s
	}
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if ruta != "" {
		v.Set("ruta", ruta)
	}
	if len(v) > 0 {
		h += "?" + v.Encode()
	}
	return h
}
