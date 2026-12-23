package api

// `GET …/changes?missing_in=v1`: los @N de principal que el tronco de una versión no tiene. Cuentan los que entraron después de
// que su línea se separara de principal, salvo los que ya se le llevaron (`graft`, también en cadena por otro tronco) y los que
// llegaron a principal desde él (trunks.Chain). Con los demás filtros (por ejemplo `label=bug`) salen los arreglos que le faltan.
// Cada uno dice además si toca el programa, solo pruebas o solo documentación (`area`), y se puede filtrar por eso.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"

	"jighub/internal/resumenrev"
	"jighub/internal/resumenrev/cargar"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// missingWindow es cuántos @N recientes de principal se miran como mucho.
const missingWindow = 5000

// missingTxs devuelve los @N de principal que faltan en el tronco `name`; si no puede, responde y devuelve false.
func (a *API) missingTxs(w http.ResponseWriter, ctx context.Context, p store.Project, name string) ([]int64, bool) {
	if a.rel.Trunks == nil || a.rel.Principal == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no tiene troncos.")
		return nil, false
	}
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return nil, false
	}
	ts, _, _, err := a.rel.Trunks.List(ctx, p, ps)
	if err != nil {
		a.failTrunk(w, err)
		return nil, false
	}
	for _, t := range ts {
		if t.Name != name {
			continue
		}
		origin, fromPrincipal := trunks.FromPrincipal(ts, name)
		if !fromPrincipal {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`missing_in` es un tronco que nació de principal, o de otro que nació de él.")
			return nil, false
		}
		from := origin + 1
		if ps.Tip >= missingWindow {
			from = max(from, ps.Tip-missingWindow+1)
		}
		if from > ps.Tip {
			return []int64{}, true
		}
		if a.rel.Refresh != nil {
			a.rel.Refresh(ctx, p, ps.Tip)
		}
		rows, err := a.d.Q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(from), Tx_2: int64(ps.Tip)})
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
			return nil, false
		}
		missing, err := a.rel.Trunks.Chain(p, ts).Missing(ctx, name, rows, origin)
		if err != nil {
			a.failTrunk(w, err)
			return nil, false
		}
		return missing, true
	}
	fail(w, http.StatusNotFound, "not_found", "No hay un tronco llamado «"+name+"» en este proyecto.")
	return nil, false
}

// missingAreas dice de qué es cada @N que falta y, con `area`, deja solo los de esa zona. Sin filtro es un dato de más: si no
// se puede leer, la lista sale sin él.
func (a *API) missingAreas(w http.ResponseWriter, ctx context.Context, p store.Project, missing []int64, area string) (map[uint64]string, []int64, bool) {
	if area != "" {
		if a.t.SearchDB == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no sabe qué archivos tocó cada cambio.")
			return nil, nil, false
		}
		if _, ready := a.pathIndexReady(w, ctx, p); !ready {
			return nil, nil, false
		}
	}
	if a.t.SearchDB == nil {
		return nil, missing, true
	}
	areas, err := cargar.ChangeAreas(ctx, a.t.SearchDB, p.ID, missing)
	if err != nil {
		if area != "" {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los archivos de cada cambio.")
			return nil, nil, false
		}
		slog.WarnContext(ctx, "api: qué falta, sin saber de qué es cada cambio", "proyecto", p.Slug, "error", err)
		return nil, missing, true
	}
	if area != "" {
		missing = slices.DeleteFunc(missing, func(tx int64) bool { return !resumenrev.InArea(areas[uint64(tx)], area) })
	}
	return areas, missing, true
}
