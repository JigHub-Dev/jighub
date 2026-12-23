package proposals

// El ancla de un comentario sobre una celda o una fila (conv.CellAnchor): lee la versión comentada del archivo, que tiene que
// estar en el cambio o en la propuesta. La usan la web y la API.

import (
	"context"
	"errors"

	"jighub/internal/celdas"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// cellAnchorMemory es lo que se aparta mientras se lee y se analiza una versión (y, en una propuesta, la otra).
const cellAnchorMemory = 64 << 20

// LandCellAnchor ancla a la celda n del archivo path del cambio @tx: la versión que dejó (side «new») o la anterior («old»).
func LandCellAnchor(ctx context.Context, jd *jigd.Client, project string, tx uint64, path, side string, n int) (*conv.Anchor, error) {
	if celdas.Noun(path) == "" || n < 1 {
		return nil, conv.ErrBadCell
	}
	ctx, release, err := tope.Heavy.Reserve(ctx, min(cellAnchorMemory, tope.Heavy.Max()))
	if err != nil {
		return nil, err
	}
	defer release()
	d, err := jd.DiffPath(ctx, project, tx, path)
	if jigd.IsNotFound(err) {
		return nil, conv.ErrBadCell
	}
	if err != nil {
		return nil, err
	}
	rel, at := "", tx
	for _, f := range d.Files {
		if f.Path != path {
			continue
		}
		rel = f.Path
		if side == "old" {
			at = tx - 1 // para jig, 0 es la punta: antes de @1 no hay nada que leer
			if f.OldPath != "" {
				rel = f.OldPath
			}
		}
	}
	if rel == "" || at == 0 || celdas.Noun(rel) != celdas.Noun(path) {
		return nil, conv.ErrBadCell
	}
	data, info, err := jd.ReadFile(ctx, project, at, rel, celdas.Limit(path))
	var large *jigd.ContentTooLarge
	switch {
	case jigd.IsNotFound(err), errors.As(err, &large):
		return nil, conv.ErrBadCell
	case err != nil:
		return nil, err
	case info.Target != "":
		return nil, conv.ErrBadCell
	}
	return conv.CellAnchor(tx, path, side, data, n)
}

// CellAnchor ancla a la celda n del archivo path de la versión actual de pr. Lee de jig: quien llama exige sesión.
func (s *Service) CellAnchor(ctx context.Context, p store.Project, pr Proposal, path, side string, n int) (*conv.Anchor, error) {
	if celdas.Noun(path) == "" || n < 1 {
		return nil, conv.ErrBadCell
	}
	ctx, release, err := s.ReserveSides(ctx, pr, cellAnchorMemory)
	if err != nil {
		return nil, err
	}
	defer release()
	sides, found, err := s.FileSides(ctx, p, pr, path, int(celdas.Limit(path)))
	if err != nil {
		return nil, err
	}
	data := sides.After
	if side == "old" {
		data = sides.Before
		if celdas.Noun(sides.OldPath) != celdas.Noun(path) {
			data = nil
		}
	}
	if !found || data == nil { // nil: no está en ese lado, o no se pudo leer (sides.Why)
		return nil, conv.ErrBadCell
	}
	return conv.CellAnchor(uint64(pr.Rev), path, side, data, n)
}
