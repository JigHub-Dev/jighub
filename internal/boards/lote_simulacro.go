package boards

// Simulacro de la edición en bloque (BulkChange.DryRun): las mismas comprobaciones de BulkEdit, sin escribir nada. No mira
// los topes de escritura, que solo se saben al escribir.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// noWrites deja que SetValue compruebe un valor sin guardarlo: son las dos únicas escrituras que hace.
type noWrites struct{ store.Querier }

func (noWrites) DeleteBoardValue(context.Context, store.DeleteBoardValueParams) error { return nil }
func (noWrites) UpsertBoardValue(context.Context, store.UpsertBoardValueParams) error { return nil }

// planArrived es CloseArrived sin cerrar ni mover: qué issues se cerrarían y cuáles no se podrían.
func (s *Service) planArrived(ctx context.Context, b Board, acc Access, actor authz.Actor, who conv.Actor, arrived []Arrival) (BulkOutcome, error) {
	if len(arrived) == 0 {
		return BulkOutcome{}, nil
	}
	ids := make([]uuid.UUID, len(arrived))
	for i, a := range arrived {
		ids[i] = a.Item
	}
	return s.BulkEdit(ctx, b, acc, actor, who, ids, BulkChange{Do: BulkClose, DryRun: true})
}
