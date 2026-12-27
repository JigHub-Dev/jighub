package api

// Las diferencias por celdas de un CSV, un TSV o un cuaderno (docs/diseno/CAMBIOS-POR-CELDAS.md): `cells=true&path=R` en el
// diff de un cambio, de un rango o de una propuesta. Misma ruta y mismo permiso que el diff de líneas. Con `format=text`
// contesta la comparación ya escrita, que es lo que enseñan las herramientas MCP y «jh».

import (
	"context"
	"errors"
	"net/http"

	"jighub/internal/celdas"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// cellsMemory es leer las dos versiones y armar la comparación, como en la web.
const cellsMemory = 96 << 20

var pCells = Param{Name: "cells", In: "query", Type: "boolean", Desc: "`true` con `path` de un `.csv`, `.tsv`, `.ipynb`, `.md`, `.geojson`, `.topojson` o `.stl`: en vez del diff de líneas contesta la comparación por filas, celdas y salidas, o por bloques en un `.md` (`kind`, `why`, `notes`, `table` o `notebook`); con `format=text`, `text` en vez de `table` y `notebook`."}

type cellsJSON struct {
	Tx      uint64 `json:"tx,omitempty"`
	From    uint64 `json:"from,omitempty"`
	To      uint64 `json:"to,omitempty"`
	Number  int    `json:"number,omitempty"`
	Version int    `json:"version,omitempty"`
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	celdas.Result
	Text string `json:"text,omitempty"`
}

// sendCells contesta; con format=text, el texto en vez de la tabla o el cuaderno.
func sendCells(w http.ResponseWriter, r *http.Request, out cellsJSON) {
	if r.URL.Query().Get("format") == "text" {
		out.Text = out.Result.Text()
		out.Table, out.Notebook = nil, nil
	}
	okDiff(w, out)
}

func wantsCells(r *http.Request) bool { return r.URL.Query().Get("cells") == "true" }

// cellsPath es el archivo pedido; con falso ya contestó.
func cellsPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	file, good := cleanPath(r.URL.Query().Get("path"))
	if !good || celdas.KindOf(file) == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Con cells=true, path es un archivo .csv, .tsv, .ipynb o .md.")
		return "", false
	}
	return file, true
}

// cellsSide lee una versión. data nil sin why es que allí no está. @0 es el árbol vacío (para jig, tx 0 sería la punta).
func (a *API) cellsSide(ctx context.Context, project string, tx uint64, file string, limit int64) (data []byte, hash, why string, err error) {
	if tx == 0 {
		return nil, "", "", nil
	}
	info, err := a.t.JD.Cat(ctx, project, tx, file)
	if jigd.IsNotFound(err) {
		return nil, "", "", nil
	}
	if err != nil {
		return nil, "", "", err
	}
	if info.Target != "" || (info.Kind != "" && info.Kind != "file") {
		return nil, "", "No es un archivo corriente.", nil
	}
	if info.Size > limit {
		return nil, "", "El archivo es demasiado grande para compararlo por celdas.", nil
	}
	data, _, err = a.t.JD.ReadFile(ctx, project, tx, file, limit)
	if err != nil {
		return nil, "", "", err
	}
	if data == nil {
		data = []byte{}
	}
	return data, info.Hash, "", nil
}

// trunkCells contesta las celdas de file entre @from y @to; out ya lleva a qué diff pertenece. st es el listado del diff, del
// que sale el nombre que tenía el archivo si se renombró (y que falla si el @N no existe).
func (a *API) trunkCells(w http.ResponseWriter, r *http.Request, p store.Project, st jigd.Diff, from, to uint64, file string, out cellsJSON) {
	old := file
	for _, f := range st.Files {
		if f.Path == file && f.OldPath != "" {
			old = f.OldPath
		}
	}
	out.Path = file
	if old != file {
		out.OldPath = old
	}
	out.Result = celdas.Result{Kind: celdas.KindOf(file)}
	if celdas.KindOf(old) != celdas.KindOf(file) {
		out.Result = celdas.OtherKind(file, old)
		immutable(w, p)
		sendCells(w, r, out)
		return
	}
	limit := celdas.Limit(file)
	before, beforeHash, why, err := a.cellsSide(r.Context(), p.JigdProject, from, old, limit)
	var after []byte
	var afterHash string
	if err == nil && why == "" {
		after, afterHash, why, err = a.cellsSide(r.Context(), p.JigdProject, to, file, limit)
	}
	switch {
	case err != nil:
		a.failJD(w, err)
		return
	case why != "":
		out.Why = why
	case before == nil && after == nil:
		fail(w, http.StatusNotFound, "not_found", "Ese archivo no está en ninguno de los dos lados.")
		return
	case beforeHash != "" && beforeHash == afterHash:
		out.Why = "Las dos versiones tienen exactamente el mismo contenido."
	default:
		out.Result = celdas.Compare(r.Context(), old, file, before, after)
	}
	immutable(w, p) // entre dos @N no cambia nunca
	sendCells(w, r, out)
}

// propCells es `…/proposals/{n}/diff?cells=true`: la versión actual contra su base. Como en la web, pide sesión porque lee la
// base de jig; quien llama ya comprobó que se ve la propuesta.
func (a *API) propCells(w http.ResponseWriter, r *http.Request, c caller, pr proposals.Proposal) {
	if c.actor.IsAnonymous() {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
		fail(w, http.StatusUnauthorized, "unauthorized", "Comparar por celdas una propuesta necesita un token.")
		return
	}
	file, good := cellsPath(w, r)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx, release, err := a.prop.Props.ReserveSides(r.Context(), pr, cellsMemory)
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	sides, found, err := a.prop.Props.FileSides(idioma.Con(r.Context(), "es"), p, pr, file, int(celdas.Limit(file)))
	switch {
	case errors.Is(err, context.Canceled):
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el archivo de la propuesta.")
		return
	case !found:
		fail(w, http.StatusNotFound, "not_found", "La versión no toca ese archivo.")
		return
	}
	out := cellsJSON{Number: pr.Number, Version: pr.Rev, Path: file}
	if sides.OldPath != file {
		out.OldPath = sides.OldPath
	}
	if sides.Why != "" {
		out.Result = celdas.Result{Kind: celdas.KindOf(file), Why: sides.Why}
	} else {
		out.Result = celdas.Compare(r.Context(), sides.OldPath, file, sides.Before, sides.After)
	}
	sendCells(w, r, out)
}
