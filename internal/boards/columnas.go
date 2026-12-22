package boards

// Columnas del tablero de tarjetas (docs/TABLEROS.md, «Columnas»): cada una es una opción de un campo de selección o una
// iteración. Aquí se crea un ítem que nace en una columna y se guardan los límites por columna.

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// MaxColumnLimit es el límite más alto que se puede poner a una columna.
const MaxColumnLimit = 999

// ErrLimit es un límite que no es un número de 1 a 999.
var ErrLimit = errors.New("el límite de una columna es un número de 1 a 999; vacío la deja sin límite")

// Column es una columna: el campo que agrupa y la opción o iteración. Value vacío es la columna «sin valor».
type Column struct {
	FieldID uuid.UUID
	Value   string
}

// columnField lee el campo de una columna, que tiene que ser de selección o de iteración.
func (s *Service) columnField(ctx context.Context, b Board, fieldID uuid.UUID) (store.BoardField, error) {
	f, err := s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: fieldID})
	if err != nil || (f.Kind != KindSelect && f.Kind != KindIteration) {
		return f, ErrField
	}
	return f, nil
}

// AddDraftIn añade un borrador que nace en la columna: el valor de la columna manda sobre la regla «al añadir».
func (s *Service) AddDraftIn(ctx context.Context, b Board, c Column, title string, actor conv.Actor) (uuid.UUID, error) {
	f, err := s.columnField(ctx, b, c.FieldID)
	if err != nil {
		return uuid.Nil, err
	}
	return s.addDraft(ctx, b, title, "", actor, func(ctx context.Context, q store.Querier, itemID uuid.UUID) error {
		return s.setValue(ctx, q, b.ID, itemID, f, c.Value, actor.Name)
	})
}

// OpenIssueIn abre un issue en el proyecto y lo pone en el tablero, en la columna. Todo va en la transacción que crea el
// issue: si la columna no vale, no se abre nada. Quien llama comprueba antes que puede abrir issues en ese proyecto.
func (s *Service) OpenIssueIn(ctx context.Context, b Board, c Column, p conv.Project, title string, actor conv.Actor) (issues.Issue, error) {
	if err := s.open(b); err != nil {
		return issues.Issue{}, err
	}
	if p.OrgID != b.OrgID {
		return issues.Issue{}, ErrIssue
	}
	f, err := s.columnField(ctx, b, c.FieldID)
	if err != nil {
		return issues.Issue{}, err
	}
	iss, err := s.issues.Create(ctx, p, actor, issues.CreateInput{Title: title,
		InTx: func(ctx context.Context, q store.Querier, number int) error {
			max, err := q.BoardMaxPosition(ctx, b.ID)
			if err != nil {
				return err
			}
			n := int32(number)
			row, err := q.InsertBoardIssueItem(ctx, store.InsertBoardIssueItemParams{BoardID: b.ID, ProjectID: &p.ID, IssueNumber: &n, Position: max + 1, AddedBy: actor.Name})
			if err != nil {
				return err
			}
			if err := s.applyRule(ctx, q, b.ID, row.ID, TriggerAdded, actor.Name); err != nil {
				return err
			}
			return s.setValue(ctx, q, b.ID, row.ID, f, c.Value, actor.Name)
		}})
	if err != nil {
		return iss, err
	}
	s.touch(ctx, b)
	return iss, nil
}

// SetLimits pone los límites de las columnas de un campo: columna (opción o iteración) → límite; 0 lo quita. Las columnas
// que no vienen no cambian.
func (s *Service) SetLimits(ctx context.Context, b Board, fieldID uuid.UUID, limits map[uuid.UUID]int) error {
	if err := s.open(b); err != nil {
		return err
	}
	f, err := s.columnField(ctx, b, fieldID)
	if err != nil {
		return err
	}
	for _, n := range limits {
		if n < 0 || n > MaxColumnLimit {
			return ErrLimit
		}
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		for id, n := range limits {
			var v *int32
			if n > 0 {
				v = ptrInt(n)
			}
			var rows int64
			var err error
			missing := ErrOption
			if f.Kind == KindSelect {
				rows, err = q.SetBoardOptionLimit(ctx, store.SetBoardOptionLimitParams{FieldID: f.ID, ID: id, ItemLimit: v})
			} else {
				missing = ErrIteration
				rows, err = q.SetBoardIterationLimit(ctx, store.SetBoardIterationLimitParams{FieldID: f.ID, ID: id, ItemLimit: v})
			}
			if err != nil {
				return err
			}
			if rows == 0 {
				return missing
			}
		}
		return nil
	})
	if err == nil {
		s.touch(ctx, b)
	}
	return err
}
