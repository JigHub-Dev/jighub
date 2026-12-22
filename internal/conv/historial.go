package conv

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// MaxHistory es cuántas versiones anteriores recientes guarda un comentario o una descripción de cada quien lo editó. Sin tope,
// editar en bucle un texto de 40 KiB llena la base.
const MaxHistory = 50

// keepVersion guarda en el historial el texto que body va a reemplazar y suelta los intermedios que sobran.
func (s *Service) keepVersion(ctx context.Context, q *store.Queries, old store.ConvComment, actor Actor, body string) error {
	err := q.AddRevision(ctx, store.AddRevisionParams{CommentID: old.ID, Rev: old.Rev, Body: old.Body, Action: "edit",
		ByName: actor.Name, ByID: actor.UserID, Minor: unticked.Replace(old.Body) == unticked.Replace(body)})
	if err != nil {
		return err
	}
	return s.prune(ctx, q, old)
}

// prune suelta las versiones intermedias que sobran, salvo las que la moderación guarda: con un reporte abierto, oculto o
// borrado por otra persona no se suelta nada, y nunca lo que había antes de la primera y de la última edición ajena, ni ningún
// texto de quien lo escribió que otra persona reemplazara: editar en bucle no es otra forma de eliminarlo (D111).
func (s *Service) prune(ctx context.Context, q *store.Queries, c store.ConvComment) error {
	versions, err := q.ListRevisions(ctx, c.ID)
	if err != nil || len(versions) <= MaxHistory {
		return err
	}
	chain, err := q.CommentChain(ctx, c.ID)
	if err != nil {
		return err
	}
	h, err := s.holdingOf(ctx, q, chain, c.ID, uuid.Nil)
	if err != nil || h.reported || h.hidden || !h.removedAt.IsZero() {
		return err
	}
	own, err := s.ownersOf(ctx, q, c, uuid.Nil)
	if err != nil {
		return err
	}
	keep, err := overwritten(ctx, versions, own)
	if err != nil {
		return err
	}
	return q.PruneRevisions(ctx, store.PruneRevisionsParams{CommentID: c.ID, Keep: MaxHistory, First: h.editedFrom, Last: h.editedUpTo, KeepIds: keep})
}

// overwritten son las versiones con un texto de quien escribió (own) que otra persona reemplazó. Nunca nil (PruneRevisions).
func overwritten(ctx context.Context, versions []store.ConvRevision, own Owners) ([]int64, error) {
	out := []int64{}
	theirs := true // lo que hay antes de la primera edición es de quien escribió
	for _, r := range versions {
		if r.Action != "edit" || r.Minor {
			continue
		}
		mine, err := own.Has(ctx, r.ByID, r.ByName)
		if err != nil {
			return nil, err
		}
		if !mine && theirs {
			out = append(out, r.ID)
		}
		theirs = mine
	}
	return out, nil
}

// Editors son quienes cambiaron el texto de un comentario (el historial conserva al menos una versión de cada uno).
func (s *Service) Editors(ctx context.Context, comment uuid.UUID) ([]string, error) {
	rows, err := s.q.ListRevisions(ctx, comment)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		if r.Action == "edit" && !slices.Contains(out, r.ByName) {
			out = append(out, r.ByName)
		}
	}
	return out, nil
}
