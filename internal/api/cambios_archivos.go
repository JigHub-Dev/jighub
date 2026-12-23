package api

// `GET …/changes?paths=true`: cada cambio de la lista con los archivos que tocó (dentro de `path`, si se filtra), para saber
// qué pasó en una carpeta sin pedir la ficha de cada @N. Solo principal.

import (
	"context"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// maxListedPaths son los archivos que van con cada cambio; paths_total dice cuántos hubo.
const maxListedPaths = 20

type touchedPathJSON struct {
	Path string `json:"path"`
	Op   string `json:"op"` // add | modify | delete
}

// addTouchedPaths pone a cada cambio de la página sus archivos bajo under («» es todo).
func (a *API) addTouchedPaths(ctx context.Context, p store.Project, under string, list []changeJSON) error {
	if a.t.SearchDB == nil {
		return nil
	}
	txs := make([]int64, len(list))
	for i, c := range list {
		txs[i] = int64(c.Tx)
	}
	found, err := autoria.TouchedPaths(ctx, a.t.SearchDB, p.ID, txs, under, maxListedPaths)
	if err != nil {
		return err
	}
	for i := range list {
		t := found[list[i].Tx]
		for _, f := range t.Paths {
			list[i].Paths = append(list[i].Paths, touchedPathJSON{Path: f.Path, Op: f.Op})
		}
		list[i].PathsTotal = t.Total
	}
	return nil
}
