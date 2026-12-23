package issues

import (
	"context"
	"errors"
	"slices"

	"jighub/internal/conv"
)

// TransferMany mueve varios issues a otro proyecto de la organización, de menor a mayor número: así un árbol movido entero
// rehace sus relaciones en el destino (transfer_relations.go). Cada uno es una transferencia como las de una en una, y un fallo
// no detiene a los demás. Los que ya se habían transferido se saltan. Quien llama comprobó project.land en los dos proyectos.
func (s *Service) TransferMany(ctx context.Context, from conv.Project, numbers []int, to conv.Project, actor conv.Actor) BulkResult {
	res := BulkResult{Failed: map[int]string{}, Errs: map[int]error{}, Moved: map[int]int{}}
	sorted := slices.Clone(numbers)
	slices.Sort(sorted)
	for _, n := range slices.Compact(sorted) {
		moved, err := s.Transfer(ctx, from, n, to, actor)
		switch {
		case err == nil:
			res.Done = append(res.Done, n)
			res.Moved[n] = moved.Issue.Number
		case errors.Is(err, ErrTransferred):
			res.Skipped = append(res.Skipped, n)
		default:
			res.Failed[n], res.Errs[n] = err.Error(), err
		}
	}
	return res
}
