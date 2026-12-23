package issues

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Sub-issues entre proyectos: «A es padre de B» con A y B en proyectos distintos, en issue_cross_links con kind 'parent' (de
// padre a hijo). Valen las reglas de cross.go. Además:
//
//   - Un issue tiene un solo padre, sea de su proyecto o de otro: poner uno sustituye al anterior. Si el anterior era de un
//     proyecto que quien lo cambia no lee, se sustituye sin decirlo (decirlo lo delataría).
//   - Ciclos y MaxDepth se miran sobre el árbol entero, pero solo por lo que quien pide puede leer.
//   - El árbol (tree.go) y el avance del padre (ficha, listas, filtros, tablero, avisos) cuentan también los de fuera, pero solo
//     los que quien mira puede leer. De uno oculto no queda hueco, ni recuento, ni lo que cuelgue de él.

const crossParent = "parent"

// walkUpTo recorre el árbol desde `from` un nivel tras otro con `step`, pasando solo por lo que quien pide puede leer estando en
// `own`. Devuelve cuántos niveles hay (contando el de `from`, hasta MaxDepth+1) y si por el camino apareció `target`.
func walkUpTo(ctx context.Context, own, from, target uuid.UUID, step func(context.Context, []uuid.UUID) ([]treeStep, error)) (int, bool, error) {
	levels, seen := 1, map[uuid.UUID]bool{from: true}
	if from == target {
		return levels, true, nil
	}
	for next := []uuid.UUID{from}; levels <= MaxDepth && len(seen) <= maxBlockWalk; levels++ {
		rows, err := step(ctx, next)
		if err != nil {
			return levels, false, err
		}
		next = nil
		for _, r := range rows {
			if seen[r.id] || !conv.CanRead(ctx, own, r.project) {
				continue
			}
			if r.id == target {
				return levels, true, nil
			}
			seen[r.id] = true
			next = append(next, r.id)
		}
		if len(next) == 0 {
			break
		}
	}
	return levels, false, nil
}

type treeStep struct{ id, project uuid.UUID }

func parentSteps(q store.Querier) func(context.Context, []uuid.UUID) ([]treeStep, error) {
	return func(ctx context.Context, ids []uuid.UUID) ([]treeStep, error) {
		rows, err := q.ParentSteps(ctx, ids)
		out := make([]treeStep, len(rows))
		for i, r := range rows {
			out[i] = treeStep{r.NextID, r.ProjectID}
		}
		return out, err
	}
}

func childSteps(q store.Querier) func(context.Context, []uuid.UUID) ([]treeStep, error) {
	return func(ctx context.Context, ids []uuid.UUID) ([]treeStep, error) {
		rows, err := q.ChildSteps(ctx, ids)
		out := make([]treeStep, len(rows))
		for i, r := range rows {
			out[i] = treeStep{r.NextID, r.ProjectID}
		}
		return out, err
	}
}

// fitsUnder dice si `child` puede colgar de `parent` mirando el árbol entero (dentro y fuera del proyecto `own`).
func fitsUnder(ctx context.Context, q *store.Queries, own, child, parent uuid.UUID) error {
	up, cycle, err := walkUpTo(ctx, own, parent, child, parentSteps(q))
	if err != nil {
		return err
	}
	if cycle {
		return ErrParentCycle
	}
	down, _, err := walkUpTo(ctx, own, child, uuid.Nil, childSteps(q))
	if err != nil {
		return err
	}
	if up+down > MaxDepth {
		return ErrDepth
	}
	return nil
}
