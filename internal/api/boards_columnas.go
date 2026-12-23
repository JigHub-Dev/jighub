package api

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/campoerr"
)

type boardLimitsIn struct {
	// Limits: nombre o id de la opción o iteración → límite; null o 0 lo quita. Las que no vienen no cambian.
	Limits map[string]*int `json:"limits"`
}

func init() {
	docs["PUT /api/v1/orgs/{org}/boards/{number}/fields/{field}/limits"] = opDoc{Tag: tBoards, Summary: "Límites de las columnas de un campo", Perm: authz.OrgProjectCreate,
		Body: boardLimitsIn{}, NoContent: true,
		Desc: "Cuántos ítems caben en cada columna (opción o iteración) antes de que el tablero avise; no bloquea. De 1 a 999; `null` o 0 lo quita."}
}

// boardLimitsSet guarda los límites de las columnas de un campo de selección o de iteración.
func (a *boardAPI) boardLimitsSet(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardLimitsIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	fields, err := a.Boards.Fields(r.Context(), b)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	f, found := fieldFrom(&boards.Data{Fields: fields}, r.PathValue("field"))
	if !found {
		a.failBoard(w, boards.ErrField)
		return
	}
	limits := map[uuid.UUID]int{}
	for ref, n := range in.Limits {
		id, ok := columnID(f, ref)
		if !ok {
			a.failBoard(w, campoerr.Con(boards.ErrOption, campoerr.Dato{Field: "limits", Expected: "por columna del campo, por nombre o id"}))
			return
		}
		if n != nil {
			limits[id] = *n
		} else {
			limits[id] = 0
		}
	}
	if err := a.Boards.SetLimits(r.Context(), b, f.ID, limits); err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// columnID busca una opción o iteración del campo por id o por nombre.
func columnID(f boards.Field, ref string) (uuid.UUID, bool) {
	for _, o := range f.Options {
		if o.ID.String() == ref || strings.EqualFold(o.Name, ref) {
			return o.ID, true
		}
	}
	for _, it := range f.Iterations {
		if it.ID.String() == ref || strings.EqualFold(it.Title, ref) {
			return it.ID, true
		}
	}
	return uuid.Nil, false
}
