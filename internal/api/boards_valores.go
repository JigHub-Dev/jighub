package api

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/campoerr"
)

// boardRaw es el valor de un campo tal como llega en JSON (texto, número o null), como lo lee el servicio.
func boardRaw(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

type newBoardValue struct {
	field boards.Field
	raw   string
}

// checkValues resuelve los `values` de un ítem nuevo (campo por nombre o id) antes de añadirlo: si uno no vale, contesta y
// no se añade nada.
func (a *boardAPI) checkValues(w http.ResponseWriter, r *http.Request, b boards.Board, in map[string]any) ([]newBoardValue, bool) {
	if len(in) == 0 {
		return nil, true
	}
	d, err := a.Boards.Load(r.Context(), b, nil)
	if err != nil {
		a.failBoard(w, err)
		return nil, false
	}
	var out []newBoardValue
	for _, ref := range slices.Sorted(maps.Keys(in)) {
		raw, ok := boardRaw(in[ref])
		if !ok {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", boards.ErrValue.Error(),
				campoerr.Dato{Field: "values", Expected: "por campo, texto o número"})
			return nil, false
		}
		f, found := fieldFrom(d, ref)
		if !found {
			a.failBoard(w, noField(d, ref))
			return nil, false
		}
		if err := f.Check(raw); err != nil {
			a.failBoard(w, valueChoices(err, f, raw))
			return nil, false
		}
		out = append(out, newBoardValue{f, raw})
	}
	return out, true
}

// putValue pone el valor de un campo y, si con eso el ítem llega a una columna que cierra, cierra el issue.
func (a *boardAPI) putValue(ctx context.Context, c caller, b boards.Board, item uuid.UUID, f boards.Field, raw string) error {
	arrival, closes, err := a.Boards.Arriving(ctx, b, a.Access.Readable(ctx, c.actor), item, f.ID, raw)
	if err != nil {
		return err
	}
	if err := a.Boards.SetValue(ctx, b, item, f.ID, raw, c.actor.Handle); err != nil {
		return valueChoices(err, f, raw)
	}
	if !closes {
		return nil
	}
	return a.closeArrived(ctx, c, b, arrival)
}

// closeArrived cierra el issue de un ítem que llegó a una columna que cierra, si quien llama puede.
func (a *boardAPI) closeArrived(ctx context.Context, c caller, b boards.Board, arrival boards.Arrival) error {
	// Cerrar pide además que el token llegue a project.land en ese proyecto; si no, la tarjeta se mueve y el issue sigue.
	p, err := a.d.Q.GetProjectByID(ctx, arrival.Project)
	if err != nil || !a.can(ctx, c, authz.ProjectLand, p) {
		return err
	}
	_, err = a.Boards.CloseArrived(ctx, b, a.Access, c.actor, a.boardActor(c), []boards.Arrival{arrival})
	return err
}
