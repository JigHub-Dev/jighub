package api

// El «no está» de un archivo o una carpeta pedidos por su ruta: además de cómo ver las que hay, dice qué fue de ella
// (internal/rutaperdida). Lo leen igual quien llama a la API, el agente por MCP y `jh`, que enseñan el mensaje tal cual.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/rutaperdida"
	"jighub/internal/store"
)

// lostBudget es lo que un «no está» gasta en averiguar qué fue de la ruta.
const lostBudget = 3 * time.Second

type lostJSON struct {
	// RemovedIn: el @N que la quitó o la movió; la última versión está en el anterior.
	RemovedIn uint64 `json:"removed_in,omitempty"`
	MovedTo   string `json:"moved_to,omitempty"`
	// AddedIn: el @N posterior al pedido que la creó.
	AddedIn uint64   `json:"added_in,omitempty"`
	Similar []string `json:"similar,omitempty"`
}

// failLostPath es failPath con lo que se sabe de la ruta; tx 0 es la punta. Quien llama ya autorizó la lectura del proyecto.
func (a *API) failLostPath(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, path string, err error) {
	if a.failBeyondTip(w, r, p, tx, err) {
		return
	}
	if !jigd.IsNotFound(err) || path == "" {
		a.failPath(w, err)
		return
	}
	found, at := a.lost(r.Context(), p, tx, path)
	say := found.Explain()
	if say == "" {
		a.failPath(w, err)
		return
	}
	failDetails(w, http.StatusNotFound, "not_found", "En @"+strconv.FormatUint(at, 10)+" no está. "+say+" "+lostStep(found),
		lostJSON{RemovedIn: found.RemovedIn, MovedTo: found.MovedTo, AddedIn: found.AddedIn, Similar: found.Similar})
}

// lostStep es qué hacer después de saber qué fue de la ruta; sin saber adónde fue ni cuándo se quitó, cómo ver las que hay.
func lostStep(f rutaperdida.Found) string {
	switch {
	case f.MovedTo != "" && f.Folder:
		return "Lista esa carpeta: GET …/tree?path=<carpeta> (en MCP, list_files; en jh, «jh archivos <org/proyecto> --ruta <carpeta>»)."
	case f.MovedTo != "":
		return "Pide esa ruta: GET …/file?path=<ruta> (en MCP, read_file; en jh, «jh archivo ver <org/proyecto> <ruta>»)."
	case f.RemovedIn > 0:
		before := strconv.FormatUint(f.RemovedIn-1, 10)
		return "Para verlo como estaba, repite con ref=" + before + " (en jh, --cambio @" + before + ")."
	}
	return noSuchPath
}

// failBeyondTip contesta, si err es un «no está» y tx va por delante de la punta, que ese @N no existe y por dónde va el tronco.
func (a *API) failBeyondTip(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, err error) bool {
	if tx == 0 || !jigd.IsNotFound(err) {
		return false
	}
	folders, e := a.t.JD.Folders(r.Context(), p.JigdProject)
	if e != nil || tx <= folders.Tip {
		return false
	}
	fail(w, http.StatusNotFound, "not_found", "No existe @"+strconv.FormatUint(tx, 10)+": el tronco va por @"+strconv.FormatUint(folders.Tip, 10)+".")
	return true
}

// lost busca qué fue de la ruta en tx (0: la punta) del tronco de ctx y devuelve el @N mirado. En principal, con el índice
// atrasado no dice nada; otro tronco se lee del `log` de jig.
func (a *API) lost(ctx context.Context, p store.Project, tx uint64, path string) (rutaperdida.Found, uint64) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(ctx, p.OrgID), lostBudget)
	defer cancel()
	folders, err := a.t.JD.Folders(ctx, p.JigdProject)
	if err != nil || tx > folders.Tip {
		return rutaperdida.Found{}, 0
	}
	if tx == 0 {
		tx = folders.Tip
	}
	src := rutaperdida.Source{Q: a.d.Q, Diff: func(ctx context.Context, tx uint64) (jigd.Diff, error) {
		return a.t.JD.DiffStat(ctx, p.JigdProject, tx)
	}}
	if jigd.TrunkOf(ctx) != "" {
		src.Log = func(ctx context.Context, q jigd.LogQuery) (jigd.LogPage, error) {
			return a.t.JD.LogQuery(ctx, p.JigdProject, q)
		}
		return rutaperdida.Find(ctx, src, p.ID, path, tx), tx
	}
	upToDate := func() bool {
		st, err := a.d.Q.GetIndexState(ctx, p.ID)
		return err == nil && uint64(st.TouchTip) >= tx
	}
	if !upToDate() {
		if _, _, err := index.Refresh(ctx, a.d.Q, a.t.JD, p); err != nil {
			slog.WarnContext(ctx, "api: índice del tronco sin poner al día", "proyecto", p.Slug, "error", err)
		} else if _, _, err := index.RefreshPaths(ctx, a.d.Q, a.t.JD, p, 80); err != nil {
			slog.WarnContext(ctx, "api: índice de rutas sin poner al día", "proyecto", p.Slug, "error", err)
		}
		if !upToDate() {
			return rutaperdida.Found{}, 0
		}
	}
	if a.t.SearchDB != nil {
		src.DB = a.t.SearchDB
	}
	return rutaperdida.Find(ctx, src, p.ID, path, tx), tx
}
