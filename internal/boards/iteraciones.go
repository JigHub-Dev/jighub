package boards

// Pasar de iteración (docs/TABLEROS.md, «Iteraciones»): lo que sigue abierto pasa de una vez a otra, por omisión la siguiente. Lo
// cerrado se queda donde se hizo. Como el resto de lo que se cambia en bloque, solo toca lo que ve quien lo pide.

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

var (
	ErrNoNextIteration = errors.New("no hay una iteración posterior: añade una antes o elige a cuál pasar")
	ErrSameIteration   = errors.New("elige una iteración distinta de la de partida")
)

// Rollover es lo que pasó.
type Rollover struct {
	Moved int
	To    Iteration
}

// RollIteration pasa los ítems abiertos de la iteración from a la iteración to (id o título; vacío, la siguiente por fecha del
// mismo campo). Quien llama ya comprobó que actor puede cambiar el tablero.
func (s *Service) RollIteration(ctx context.Context, b Board, acc Access, actor authz.Actor, from uuid.UUID, to, by string) (Rollover, error) {
	var out Rollover
	if err := s.open(b); err != nil {
		return out, err
	}
	d, err := s.Load(ctx, b, acc.Readable(ctx, actor))
	if err != nil {
		return out, err
	}
	field, target, err := rolloverTarget(d.Fields, from, to)
	if err != nil {
		return out, err
	}
	out.To = target
	var items []uuid.UUID
	for _, it := range d.Items {
		if v, has := it.Values[field]; has && v.IterationID == from && it.Open() {
			items = append(items, it.ID)
		}
	}
	if len(items) == 0 {
		return out, nil
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		for _, id := range items {
			if err := q.UpsertBoardValue(ctx, store.UpsertBoardValueParams{ItemID: id, FieldID: field, UpdatedBy: by, IterationID: &target.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Moved = len(items)
	s.touch(ctx, b)
	return out, nil
}

// rolloverTarget busca el campo de la iteración de partida y la de destino.
func rolloverTarget(fields []Field, from uuid.UUID, to string) (uuid.UUID, Iteration, error) {
	for _, f := range fields {
		for _, start := range f.Iterations {
			if start.ID != from {
				continue
			}
			to = strings.TrimSpace(to)
			if to == "" {
				var next Iteration
				for _, it := range f.Iterations {
					if it.Start.After(start.Start) && (next.ID == uuid.Nil || it.Start.Before(next.Start)) {
						next = it
					}
				}
				if next.ID == uuid.Nil {
					return uuid.Nil, Iteration{}, ErrNoNextIteration
				}
				return f.ID, next, nil
			}
			id, idErr := uuid.Parse(to)
			for _, it := range f.Iterations {
				if (idErr == nil && it.ID == id) || strings.EqualFold(it.Title, to) {
					if it.ID == from {
						return uuid.Nil, Iteration{}, ErrSameIteration
					}
					return f.ID, it, nil
				}
			}
			return uuid.Nil, Iteration{}, ErrIteration
		}
	}
	return uuid.Nil, Iteration{}, ErrIteration
}
