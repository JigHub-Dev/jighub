package analysis

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// NewSinceLast dice cuáles de list no estaban en el informe anterior de su herramienta y categoría. No es el «nuevo» del check,
// que compara con el último @N verde (checks.go): esto dice qué trajo el último envío.
func (s *Service) NewSinceLast(ctx context.Context, project uuid.UUID, list []Finding) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(list) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, f := range list {
		ids[i] = f.ID
	}
	fresh, err := s.Q.ListAnalysisNewFindings(ctx, store.ListAnalysisNewFindingsParams{ProjectID: project, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, id := range fresh {
		out[id] = true
	}
	return out, nil
}
