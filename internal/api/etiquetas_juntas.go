package api

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/labels"
)

// Varias etiquetas en una sola petición, en una discusión, una propuesta o un cambio: entran todas o ninguna.
//
//	PATCH /api/v1/projects/{org}/{project}/discussions/{number}/labels
//	PATCH /api/v1/projects/{org}/{project}/proposals/{number}/labels
//	PATCH /api/v1/projects/{org}/{project}/changes/{tx}/labels

// labelsIn son los nombres que se ponen y los que se quitan.
type labelsIn struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// labelsPerRequest es cuántos cambios de etiquetas caben en una petición.
const labelsPerRequest = 100

// labelsChange lee el cuerpo y aplica los cambios a sub. Quien llama ya comprobó el permiso y que sub existe.
func (a *API) labelsChange(w http.ResponseWriter, r *http.Request, c caller, svc *labels.Service, sub conv.Subject) {
	var in labelsIn
	if !strictJSON(w, r, &in) {
		return
	}
	if n := len(in.Add) + len(in.Remove); n == 0 || n > labelsPerRequest {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di en add o en remove qué etiquetas cambian, hasta 100 en total.")
		return
	}
	byName, err := svc.IDs(r.Context(), sub.Project)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las etiquetas.")
		return
	}
	ids := func(names []string) ([]uuid.UUID, bool) {
		out := make([]uuid.UUID, len(names))
		for i, name := range names {
			id, found := byName[strings.ToLower(name)]
			if !found {
				fail(w, http.StatusNotFound, "not_found", "No existe la etiqueta «"+name+"» en el proyecto: no se cambió ninguna.")
				return nil, false
			}
			out[i] = id
		}
		return out, true
	}
	add, good := ids(in.Add)
	if !good {
		return
	}
	remove, good := ids(in.Remove)
	if !good {
		return
	}
	if err := svc.Change(r.Context(), sub, add, remove, c.convActor()); err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
