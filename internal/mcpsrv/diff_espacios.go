package mcpsrv

// Pedir un diff recortado para gastar menos: lo recorta la API (`ignore_space` y `context`); aquí se pide y se dice qué faltó.

import (
	"fmt"
	"net/url"
	"strconv"
)

type trimInput struct {
	IgnoreSpace bool `json:"ignore_space,omitempty" jsonschema:"con path o since: ignora cambios de espacios; repítelo al seguir con diff_from"`
	Context     *int `json:"context,omitempty" jsonschema:"con path o since: líneas de contexto, 0 a 3 (3); repítelo al seguir con diff_from"`
}

// suffix son los parámetros de más de una ruta de la API que ya lleva «?».
func (in trimInput) suffix() string {
	q := url.Values{}
	in.set(q)
	if len(q) == 0 {
		return ""
	}
	return "&" + q.Encode()
}

func (in trimInput) set(q url.Values) {
	if in.IgnoreSpace {
		q.Set("ignore_space", "true")
	}
	if in.Context != nil {
		q.Set("context", strconv.Itoa(*in.Context))
	}
}

// spaceNote es lo que se dice junto a un diff del que se quitó lo que solo eran espacios; vacío si no se quitó nada.
func spaceNote(hidden int, only bool) string {
	switch {
	case only:
		return "Solo cambió en espacios: sin diff."
	case hidden > 0:
		return fmt.Sprintf("Líneas que solo cambiaban espacios, ocultas: %d.", hidden)
	}
	return ""
}
