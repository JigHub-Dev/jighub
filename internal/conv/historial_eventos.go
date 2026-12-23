package conv

import (
	"context"

	"jighub/internal/store"
)

// EventEntries arma unas entradas de evento como las ve v en la línea de tiempo: con lo de miembros, los enlaces y los
// títulos anteriores tachados igual que en la página.
func (s *Service) EventEntries(ctx context.Context, sub Subject, v Viewer, events []store.ConvEvent) ([]Entry, error) {
	if err := s.subjectOK(sub); err != nil {
		return nil, err
	}
	return s.assemble(ctx, sub, v, convData{events: events}).Entries, nil
}
