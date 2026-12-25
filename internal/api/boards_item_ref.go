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
	ids, err := a.itemRefs(ctx, c, b, []string{ref})
	if err != nil {
		return uuid.Nil, err
	}
	if ids[0] == uuid.Nil {
		return uuid.Nil, boards.ErrItem
	}
	return ids[0], nil
}

// itemRefs es itemByRef para varias a la vez, con una sola carga del tablero. La que no se encuentra queda como uuid.Nil,
// que no es de ningún ítem.
func (a *boardAPI) itemRefs(ctx context.Context, c caller, b boards.Board, refs []string) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, len(refs))
	var byRef map[string]uuid.UUID
	for i, ref := range refs {
		ref = a.Boards.LocalRef(ctx, b, strings.TrimSpace(ref))
		if id, err := uuid.Parse(ref); err == nil {
			ids[i] = id
			continue
		}
		if !strings.Contains(ref, "#") {
			continue
		}
		if byRef == nil {
			d, err := a.Boards.Load(ctx, b, a.Access.Readable(ctx, c.actor))
			if err != nil {
				return nil, err
			}
			byRef = make(map[string]uuid.UUID, len(d.Items))
			for _, it := range d.Items {
				if !it.Draft {
					byRef[strings.ToLower(it.Ref())] = it.ID
				}
			}
		}
		ids[i] = byRef[strings.ToLower(ref)]
	}
	return ids, nil
}
