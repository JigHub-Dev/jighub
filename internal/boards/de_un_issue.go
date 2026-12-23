package boards

// En qué tableros está un issue y con qué valores. Aquí no se filtra por permisos: quien llama enseña solo los tableros que
// se pueden leer, y los ítems archivados solo a quien puede cambiar el tablero.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// IssueBoard es un issue puesto en un tablero.
type IssueBoard struct {
	Board    Board
	ItemID   uuid.UUID
	Archived bool
	Values   []IssueValue // solo los campos con valor, en el orden del tablero
}

// IssueValue es un campo del tablero y lo que vale en ese issue.
type IssueValue struct {
	Field string
	Value string
}

// IssueBoards son los tableros de la organización donde está el issue, por número.
func (s *Service) IssueBoards(ctx context.Context, orgID, projectID uuid.UUID, number int) ([]IssueBoard, error) {
	rows, err := s.q.ListIssueBoardItems(ctx, store.ListIssueBoardItemsParams{OrgID: orgID, ProjectID: projectID, IssueNumber: int32(number)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ItemID)
	}
	vals, err := s.q.ListItemFieldValues(ctx, ids)
	if err != nil {
		return nil, err
	}
	byItem := map[uuid.UUID][]IssueValue{}
	for _, v := range vals {
		if v.Value != "" {
			byItem[v.ItemID] = append(byItem[v.ItemID], IssueValue{Field: v.Name, Value: v.Value})
		}
	}
	out := make([]IssueBoard, 0, len(rows))
	for _, r := range rows {
		b, err := s.Get(ctx, orgID, int(r.Number))
		if err != nil {
			return nil, err
		}
		out = append(out, IssueBoard{Board: b, ItemID: r.ItemID, Archived: r.ArchivedAt.Valid, Values: byItem[r.ItemID]})
	}
	return out, nil
}
