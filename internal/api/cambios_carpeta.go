package api

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strings"

	"jighub/internal/index"
	"jighub/internal/store"
)

// `GET …/changes?path=` de una carpeta (docs/diseno/SEGUIR-UNA-RUTA.md). jig solo filtra `log` por archivo (C8 de
// docs/PETICIONES-A-JIG.md), así que los @N de una carpeta salen del índice de rutas y se cruzan como los de una etiqueta.

// maxDirTxs es cuántos cambios de una carpeta se traen del índice por petición; lo anterior se pide con el cursor.
const maxDirTxs = 1000

// folderPath dice si path es una carpeta: acaba en «/», lo es en la punta o ya no está y el índice tiene cambios debajo.
// prefix es "carpeta/", o "" si es la raíz.
func (a *API) folderPath(ctx context.Context, p store.Project, path string) (prefix string, isDir bool) {
	clean, ok := cleanPath(path)
	if !ok {
		return "", false // no es una ruta: que lo diga jig
	}
	if clean == "" {
		return "", true
	}
	if !strings.HasSuffix(path, "/") {
		info, err := a.t.JD.Cat(ctx, p.JigdProject, 0, clean)
		switch {
		case err != nil:
			under, qerr := a.d.Q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: clean + "/", Tx: math.MaxInt64, Limit: 1})
			if qerr != nil || len(under) == 0 {
				return "", false
			}
		case info.Kind != "dir":
			return "", false
		}
	}
	return clean + "/", true
}

// folderTxs son los @N menores o iguales que before que tocaron algo bajo prefix, del más nuevo al más viejo; floor es el más
// viejo si se llenó el tope (queda historia por debajo), o 0.
func (a *API) folderTxs(w http.ResponseWriter, ctx context.Context, p store.Project, prefix string, before int64) (txs []int64, floor int64, ok bool) {
	if _, ok := a.pathIndexReady(w, ctx, p); !ok {
		return nil, 0, false
	}
	rows, err := a.d.Q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: prefix, Tx: before, Limit: maxDirTxs})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return nil, 0, false
	}
	txs = make([]int64, len(rows))
	for i, r := range rows {
		txs[i] = r.Tx
	}
	if len(txs) == maxDirTxs {
		floor = txs[len(txs)-1]
	}
	return txs, floor, true
}

// pathIndexReady deja el índice de rutas al día con la punta, que devuelve. Con el índice atrasado faltarían justo los cambios
// nuevos: si no llega a tiempo responde 503.
func (a *API) pathIndexReady(w http.ResponseWriter, ctx context.Context, p store.Project) (tip uint64, ok bool) {
	folders, err := a.t.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return 0, false
	}
	upToDate := func() bool {
		st, err := a.d.Q.GetIndexState(ctx, p.ID)
		return folders.Tip == 0 || err == nil && uint64(st.TouchTip) >= folders.Tip
	}
	if !upToDate() {
		cctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
		defer cancel()
		if _, _, err := index.Refresh(cctx, a.d.Q, a.t.JD, p); err != nil {
			slog.WarnContext(ctx, "api: índice del tronco sin poner al día", "proyecto", p.Slug, "error", err)
		} else if _, _, err := index.RefreshPaths(cctx, a.d.Q, a.t.JD, p, 80); err != nil {
			slog.WarnContext(ctx, "api: índice de rutas sin poner al día", "proyecto", p.Slug, "error", err)
		}
		if !upToDate() {
			w.Header().Set("Retry-After", "10")
			fail(w, http.StatusServiceUnavailable, "index_pending", "El índice de rutas todavía se está armando; reintenta en unos segundos.")
			return 0, false
		}
	}
	return folders.Tip, true
}
