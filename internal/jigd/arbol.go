package jigd

import (
	"context"
	"encoding/json"
	"errors"
)

// `tree_files` es la lista entera de archivos de un @N en páginas, con las mismas reglas que `tree`. Solo la tiene `jighubd`.
func init() { readOnlyOps["tree_files"] = true }

// ListedFile es un archivo de `tree_files`, con lo que `tree` dice de él.
type ListedFile struct {
	Path, Hash string
	Size       int64
	LastTx     uint64
}

// UnmarshalJSON lee la forma corta en que viaja: [ruta, huella, tamaño, último cambio].
func (f *ListedFile) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[4]any{&f.Path, &f.Hash, &f.Size, &f.LastTx})
}

// FileList es una página de `tree_files`, en orden de los bytes de la ruta. Next es desde dónde se sigue; vacío al acabar.
type FileList struct {
	Tx    uint64       `json:"tx"`
	Files []ListedFile `json:"files"`
	Next  string       `json:"next"`
}

// TreeFiles pide la página de los archivos de @tx (0 es la punta) que van detrás de after. known es false, sin error, si el
// motor no conoce la llamada.
func (c *Client) TreeFiles(ctx context.Context, project string, tx uint64, after string) (list FileList, known bool, err error) {
	args := map[string]any{"project": project}
	if tx > 0 {
		args["tx"] = tx
	}
	if after != "" {
		args["cursor"] = after
	}
	err = c.Call(ctx, "tree_files", args, &list)
	// Un 404 de quien no habla como jig es un proxy que no publica la ruta.
	var e *Error
	if after == "" && errors.As(err, &e) && (e.Code == CodeOutdated || e.NotJig && e.Code == "NotFound") {
		return FileList{}, false, nil
	}
	return list, err == nil, err
}
