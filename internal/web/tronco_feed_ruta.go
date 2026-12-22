package web

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"jighub/internal/store"
)

// El feed del tronco por ruta (docs/diseno/SEGUIR-UNA-RUTA.md): `tronco.atom?ruta=` de un archivo o de una carpeta.

// maxFeedRuta es la ruta más larga que admite el filtro.
const maxFeedRuta = 1024

// pathTxs son los últimos atomEntries @N que tocaron rel, sea un archivo o una carpeta, según el índice de rutas (también de lo
// que ya no existe). Nunca es nil: sin cambios, el filtro no deja pasar nada.
func (s *Server) pathTxs(ctx context.Context, p store.Project, rel string, tip uint64) ([]int64, error) {
	s.ensurePaths(ctx, p, tip) // si va atrasado, lo nuevo saldrá en la siguiente lectura del lector
	files, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: rel, Tx: int64(tip), Limit: atomEntries})
	if err != nil {
		return nil, err
	}
	dirs, err := s.q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: rel + "/", Tx: int64(tip), Limit: atomEntries})
	if err != nil {
		return nil, err
	}
	txs := make([]int64, 0, len(files)+len(dirs))
	for _, r := range files {
		txs = append(txs, r.Tx)
	}
	for _, r := range dirs {
		txs = append(txs, r.Tx)
	}
	slices.Sort(txs)
	txs = slices.Compact(txs)
	slices.Reverse(txs)
	return txs[:min(len(txs), atomEntries)], nil
}

// feedHref es el feed del tronco de una ruta ("" es todo).
func feedHref(base, rel string) string {
	if rel = strings.Trim(rel, "/"); rel == "" {
		return base + "/tronco.atom"
	}
	return base + "/tronco.atom?ruta=" + url.QueryEscape(rel)
}
