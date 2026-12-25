package boards

// Columnas que cierran (docs/TABLEROS.md): una opción de selección puede pedir que el issue se cierre al llegar a ella. Cierra solo
// lo que quien lo mueve podría cerrar por su cuenta: pasa por el mismo lote que «cerrar» (BulkEdit). Si no puede, la tarjeta se
// mueve igual y el issue sigue abierto. Las reglas y las automatizaciones que ponen el valor no cierran nada.

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Arrival es un ítem que, con un cambio de valor, llega a una columna que cierra su issue.
type Arrival struct {
	Item, Field, Option, Project uuid.UUID
}

// SetOptionCloses dice si llegar a esa columna cierra el issue.
func (s *Service) SetOptionCloses(ctx context.Context, b Board, optionID uuid.UUID, closes bool) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardOption(ctx, store.GetBoardOptionParams{BoardID: b.ID, ID: optionID}); err != nil {
		return ErrOption
	}
	if err := s.q.SetBoardOptionCloses(ctx, store.SetBoardOptionClosesParams{ID: optionID, ClosesIssue: closes}); err != nil {
		return err
	}
	s.touch(ctx, b)
	return nil
}

// Arriving dice, ANTES de cambiar el valor, si raw (id o nombre de opción) lleva el ítem a una columna que cierra: es un issue
// abierto que quien lo mueve ve y que no está ya en ella.
func (s *Service) Arriving(ctx context.Context, b Board, readable func(uuid.UUID) bool, itemID, fieldID uuid.UUID, raw string) (Arrival, bool, error) {
	return s.arriving(ctx, b, readable, itemID, fieldID, raw, false)
}

// Arrived es Arriving para un ítem recién añadido, que ya tiene el valor puesto.
func (s *Service) Arrived(ctx context.Context, b Board, readable func(uuid.UUID) bool, itemID, fieldID uuid.UUID, raw string) (Arrival, bool, error) {
	return s.arriving(ctx, b, readable, itemID, fieldID, raw, true)
}

func (s *Service) arriving(ctx context.Context, b Board, readable func(uuid.UUID) bool, itemID, fieldID uuid.UUID, raw string, fresh bool) (Arrival, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Arrival{}, false, nil
	}
	opts, err := s.q.ListBoardOptions(ctx, b.ID)
	if err != nil {
		return Arrival{}, false, err
	}
	id, idErr := uuid.Parse(raw)
	target := uuid.Nil
	for _, o := range opts {
		if o.FieldID == fieldID && o.ClosesIssue && ((idErr == nil && o.ID == id) || strings.EqualFold(o.Name, raw)) {
			target = o.ID
		}
	}
	if target == uuid.Nil {
		return Arrival{}, false, nil
	}
	d, err := s.Load(ctx, b, readable)
	if err != nil {
		return Arrival{}, false, err
	}
	if fresh {
		for _, it := range d.Items {
			if it.ID == itemID {
				delete(it.Values, fieldID)
			}
		}
	}
	a, ok := arrivalIn(d.Items, itemID, fieldID, target)
	return a, ok, nil
}

// arrivalIn busca el ítem entre los que se ven y dice si de verdad llega.
func arrivalIn(items []Item, itemID, fieldID, option uuid.UUID) (Arrival, bool) {
	for _, it := range items {
		if it.ID != itemID {
			continue
		}
		if it.Draft || !it.Open() {
			return Arrival{}, false
		}
		if v, has := it.Values[fieldID]; has && v.OptionID == option {
			return Arrival{}, false
		}
		return Arrival{Item: itemID, Field: fieldID, Option: option, Project: it.ProjectID}, true
	}
	return Arrival{}, false
}

// CloseArrived cierra como resueltos los issues que acaban de llegar y los deja en la columna elegida aunque la regla «al cerrar»
// los moviera.
func (s *Service) CloseArrived(ctx context.Context, b Board, acc Access, actor authz.Actor, who conv.Actor, arrived []Arrival) (BulkOutcome, error) {
	if len(arrived) == 0 {
		return BulkOutcome{}, nil
	}
	ids := make([]uuid.UUID, len(arrived))
	for i, a := range arrived {
		ids[i] = a.Item
	}
	out, err := s.BulkEdit(ctx, b, acc, actor, who, ids, BulkChange{Do: BulkClose})
	if err != nil {
		return out, err
	}
	for _, a := range arrived {
		if err := s.SetValue(ctx, b, a.Item, a.Field, a.Option.String(), who.Name); err != nil {
			return out, err
		}
	}
	return out, nil
}

// CloseNotice es lo que se le dice a quien movió la tarjeta.
func (o BulkOutcome) CloseNotice() string {
	var parts []string
	switch {
	case o.Done == 1:
		parts = append(parts, "Cerré el issue.")
	case o.Done > 1:
		parts = append(parts, "Cerré "+strconv.Itoa(o.Done)+" issues.")
	}
	for _, f := range o.Failed {
		parts = append(parts, f.Ref+" sigue abierto: "+f.Why+".")
	}
	return strings.Join(parts, " ")
}
