package api

// Un marcador («@produccion», «v1.4», «verde») vale donde va un @N al leer código y al comparar, como un tag en git.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/trunks"
)

// markerRefs cambia en la petición los nombres de marcador de esos parámetros por su @N, en el tronco del contexto. Lo que no
// parece un marcador se queda como está, para que lo lea (o lo rechace) quien sigue. false: ya respondió.
func (a *API) markerRefs(w http.ResponseWriter, r *http.Request, p store.Project, keys ...string) (*http.Request, bool) {
	q := r.URL.Query()
	var list []markerJSON
	changed := false
	for _, k := range keys {
		name := strings.ToLower(strings.TrimPrefix(q.Get(k), "@"))
		if name == "tip" || (trunks.ValidMarkerName(name) != nil && name != "verde" && name != "verde-completo") {
			continue
		}
		if a.rel.Trunks == nil || a.rel.Principal == nil {
			return r, true
		}
		if list == nil {
			var err error
			if list, err = a.markers(r.Context(), p); err != nil {
				a.failTrunk(w, err)
				return r, false
			}
		}
		var tx uint64
		for _, m := range list {
			if m.Name == name {
				tx = m.Tx
				break
			}
		}
		if tx == 0 {
			fail(w, http.StatusNotFound, "not_found", "No hay un marcador con ese nombre: "+k+" es un número de cambio o un marcador (verde).")
			return r, false
		}
		q.Set(k, strconv.FormatUint(tx, 10))
		changed = true
	}
	if !changed {
		return r, true
	}
	out := r.Clone(r.Context())
	out.URL.RawQuery = q.Encode()
	return out, true
}
