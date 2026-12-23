package api

// Un ítem de un tablero se nombra por su id o, si es un issue, por proyecto#12: quien planifica tiene el número del issue y
// no el id del ítem.

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/boards"
)

// itemByRef resuelve ref a un id de ítem. Por proyecto#12 solo encuentra lo que quien llama puede leer y no está archivado.
func (a *boardAPI) itemByRef(ctx context.Context, c caller, b boards.Board, ref string) (uuid.UUID, error) {
	ref = a.Boards.LocalRef(ctx, b, strings.TrimSpace(ref))
	if id, err := uuid.Parse(ref); err == nil {
		return id, nil
	}
	if !strings.Contains(ref, "#") {
		return uuid.Nil, boards.ErrItem
	}
	d, err := a.Boards.Load(ctx, b, a.Access.Readable(ctx, c.actor))
	if err != nil {
		return uuid.Nil, err
	}
	for _, it := range d.Items {
		if !it.Draft && strings.EqualFold(it.Ref(), ref) {
			return it.ID, nil
		}
	}
	return uuid.Nil, boards.ErrItem
}
