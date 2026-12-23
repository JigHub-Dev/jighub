package issues

// Ordenar varios issues de la cola de una vez (docs/diseno/COLA-DE-AGENTES.md, «Orden a mano»): los nombrados salen, en el
// orden dado, delante de los demás de su prioridad; con prioridad, antes pasan todos a ella. No toca el texto visto ni los
// intentos. Los permisos los deciden la web y la API: como mover uno, es cosa de una persona.

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// QueueOrderMax es cuántos se nombran de una vez.
const QueueOrderMax = 100

var ErrQueueOrder = errors.New("di de 1 a 100 números de issue o el de un plan, no las dos cosas")

// QueueOrdered es lo que se ordenó.
type QueueOrdered struct {
	Done      []int // en el orden en que quedan
	NotQueued []int // los que no están en la cola
	// Mixed: había de varias prioridades; salen por prioridad y el orden dado vale dentro de cada una.
	Mixed bool
}

// OrderQueued pone delante los de numbers, o lo que esté en la cola del plan de under (en el orden en que ya está). priority,
// si no es nil, se les pone a todos antes.
func (s *Service) OrderQueued(ctx context.Context, p conv.Project, numbers []int, under int, priority *int) (QueueOrdered, error) {
	var out QueueOrdered
	if (under == 0) == (len(numbers) == 0) || len(numbers) > QueueOrderMax || under < 0 {
		return out, ErrQueueOrder
	}
	if priority != nil && (*priority < -1 || *priority > 1) {
		return out, ErrPriority
	}
	var plan map[int]bool
	if under > 0 {
		var err error
		if plan, err = s.PlanNumbers(ctx, p, under); err != nil {
			return out, err
		}
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		out = QueueOrdered{}
		// El mismo cierre que poner, mover y tomar.
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		rows, err := q.QueueRanking(ctx, p.ID)
		if err != nil {
			return err
		}
		at := map[int]int{}
		for k, r := range rows {
			at[int(r.Number)] = k
		}
		want := numbers
		if under > 0 {
			want = nil
			for _, r := range rows {
				if plan[int(r.Number)] {
					want = append(want, int(r.Number))
				}
			}
		}
		var listed []uuid.UUID
		seen := map[int]bool{}
		groups := []int16{}
		for _, n := range want {
			if seen[n] {
				continue
			}
			seen[n] = true
			k, queued := at[n]
			if !queued {
				out.NotQueued = append(out.NotQueued, n)
				continue
			}
			if priority != nil && rows[k].Priority != int16(*priority) {
				if err := q.QueueSetPriority(ctx, store.QueueSetPriorityParams{IssueID: rows[k].IssueID, Priority: int16(*priority)}); err != nil {
					return err
				}
				rows[k].Priority, rows[k].Ranked = int16(*priority), false
			}
			listed = append(listed, rows[k].IssueID)
			out.Done = append(out.Done, n)
			if !slices.Contains(groups, rows[k].Priority) {
				groups = append(groups, rows[k].Priority)
			}
		}
		out.Mixed = len(groups) > 1
		for _, g := range groups {
			var current []uuid.UUID
			ranked := map[uuid.UUID]bool{}
			for _, r := range rows {
				if r.Priority == g {
					current = append(current, r.IssueID)
					ranked[r.IssueID] = r.Ranked
				}
			}
			for k, id := range rankedFirst(listed, current, ranked) {
				rank := int32(k + 1)
				if err := q.QueueSetRank(ctx, store.QueueSetRankParams{IssueID: id, ManualRank: &rank}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return out, err
}

// rankedFirst son los que llevan puesto en una prioridad, en orden: los nombrados que están en ella y después los que ya lo
// tenían. Los demás se quedan sin puesto, con su desempate de siempre.
func rankedFirst[T comparable](listed, current []T, ranked map[T]bool) []T {
	var out []T
	for _, x := range listed {
		if slices.Contains(current, x) {
			out = append(out, x)
		}
	}
	for _, x := range current {
		if ranked[x] && !slices.Contains(listed, x) {
			out = append(out, x)
		}
	}
	return out
}
