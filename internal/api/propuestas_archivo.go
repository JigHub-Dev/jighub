package api

import (
	"fmt"
	"net/http"
	"strconv"
	"unicode/utf8"

	"jighub/internal/campoerr"
	"jighub/internal/proposals"
)

// propFile es GET …/proposals/{n}/file?path=: un archivo entero tal como queda con la versión actual, para revisarlo sin tener
// solo su diff. Lo lee quien ve la propuesta y, como «Archivo entero» en la web, identificándose.

type propFileJSON struct {
	Number     int    `json:"number"`
	Version    int    `json:"version"`
	BaseTx     uint64 `json:"base_tx"`
	Path       string `json:"path"`
	OldPath    string `json:"old_path,omitempty"`
	Op         string `json:"op"` // add | modify | rename
	Size       int64  `json:"size"`
	Executable bool   `json:"executable"`
	Encoding   string `json:"encoding"` // utf-8 | base64
	Content    string `json:"content"`
	// Solo con `on_tip`.
	Marked    bool   `json:"marked,omitempty"`     // lleva las dos versiones entre marcas
	MovedFrom string `json:"moved_from,omitempty"` // el tronco lo renombró: `path` es el nombre de ahora
}

func (a *API) propFile(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	path, good := cleanPath(r.URL.Query().Get("path"))
	if !good || path == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path (la ruta de un archivo).")
		return
	}
	if onTip, _ := strconv.ParseBool(r.URL.Query().Get("on_tip")); onTip {
		a.propFileOnTip(w, r, c, pr, path)
		return
	}
	ctx, release, err := a.prop.Props.ReserveView(r.Context(), pr) // el mismo tope que ver su diff
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	f, found, err := a.prop.Props.ResultingFile(r.Context(), pr, path)
	switch {
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el archivo de la propuesta.")
		return
	case !found:
		fail(w, http.StatusNotFound, "not_found", fmt.Sprintf("La propuesta no toca ese archivo: sin ella se lee con GET …/file (su base es @%d). Si va encadenada, puede cambiarlo una de debajo.", pr.BaseTx))
		return
	case f.Path != path:
		fail(w, http.StatusNotFound, "not_found", "La propuesta lleva ese archivo a "+f.Path+": pídelo con esa ruta.")
		return
	case f.Op == "delete":
		fail(w, http.StatusNotFound, "not_found", "La propuesta borra ese archivo.")
		return
	case f.Purged:
		fail(w, http.StatusGone, "gone", proposals.PurgedNote(pr.MergedTx))
		return
	}
	raw := r.URL.Query().Get("format") == "raw"
	switch {
	case raw:
		ct := "application/octet-stream"
		if utf8.Valid(f.Content) {
			ct = "text/plain; charset=utf-8"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Content-Disposition", "inline")
		_, _ = w.Write(f.Content)
		return
	case len(f.Content) > maxFileBytes:
		failDetails(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 2 MiB: pídelo con format=raw (en jh, «propuesta archivo … --a ARCHIVO»).",
			map[string]any{"size": len(f.Content), "version": pr.Rev, "base_tx": pr.BaseTx})
		return
	}
	out := propFileJSON{Number: pr.Number, Version: pr.Rev, BaseTx: pr.BaseTx, Path: f.Path, OldPath: f.OldPath, Op: f.Op, Size: int64(len(f.Content)), Executable: f.Executable}
	if utf8.Valid(f.Content) {
		out.Encoding, out.Content = "utf-8", string(f.Content)
	} else {
		out.Encoding, out.Content = "base64", base64Std(f.Content)
	}
	okDiff(w, out) // código: sin escapar <, > y &
}

// propFileOnTip es propFile con on_tip: el archivo ya mezclado con la punta.
func (a *API) propFileOnTip(w http.ResponseWriter, r *http.Request, c caller, pr proposals.Proposal, path string) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if pr.State != proposals.StateOpen {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "`on_tip` es para resolver una propuesta abierta.", campoerr.Dato{Field: "on_tip"})
		return
	}
	f, found, err := a.prop.Props.FileOnTip(r.Context(), p, pr, path)
	switch {
	case err != nil:
		a.failProp(w, err)
		return
	case !found:
		fail(w, http.StatusNotFound, "not_found", "La propuesta no toca ese archivo.")
		return
	case f.Delete:
		fail(w, http.StatusNotFound, "not_found", "La propuesta borra ese archivo.")
		return
	case f.Gone:
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "El tronco ya no tiene "+path+": súbelo de nuevo entero con la versión nueva, o sácalo de la propuesta con `--borrar` y `--mantener` (en la API, `delete` con `keep_rest`).", campoerr.Dato{Field: "path"})
		return
	case f.Unmerged:
		failDetails(w, http.StatusUnprocessableEntity, "invalid", path+" no se puede juntar solo (no es texto, o la propuesta va encadenada): sube el archivo como deba quedar.", campoerr.Dato{Field: "path"})
		return
	}
	if r.URL.Query().Get("format") == "raw" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Jig-Tx", strconv.FormatUint(f.Tip, 10))
		_, _ = w.Write(f.Content)
		return
	}
	if len(f.Content) > maxFileBytes {
		failDetails(w, http.StatusUnprocessableEntity, "too_large", "El archivo pasa de 2 MiB: pídelo con format=raw.", map[string]any{"size": len(f.Content)})
		return
	}
	out := propFileJSON{Number: pr.Number, Version: pr.Rev, BaseTx: f.Tip, Path: f.Path, Op: "modify", Size: int64(len(f.Content)),
		Encoding: "utf-8", Content: string(f.Content), Marked: f.Marked, MovedFrom: f.MovedFrom}
	if !utf8.Valid(f.Content) {
		out.Encoding, out.Content = "base64", base64Std(f.Content)
	}
	okDiff(w, out)
}
