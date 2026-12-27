package review

// Envío de una revisión por lotes («Submit review» de GitHub): publica de golpe los comentarios pendientes de quien revisa
// (conv.PublishPending) y, si eligió «Revisado, sin reparos» o «Con reparos», deja además la revisión posterior con su resumen
// (Add). «Comentar» publica solo los comentarios.

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Tipos de envío de una revisión por lotes.
const (
	BatchComment = "comment" // solo publica los comentarios
	BatchOK      = "ok"      // revisado, sin reparos
	BatchConcern = "concern" // con reparos (el resumen es obligatorio)
)

// ErrBatchState: el tipo de envío no es ninguno de los tres.
var ErrBatchState = idioma.NuevoError(textos.ProyectoBaseBRevisionLote)

// SubmitBatch publica los comentarios pendientes de actor en el @N y, según state, deja la revisión. Devuelve cuántos
// comentarios se publicaron. «Comentar» sin comentarios pendientes no tiene nada que enviar (conv.ErrNoPending); «revisado» o «con
// reparos» sí se puede enviar sin comentarios (es lo mismo que el formulario de revisión). La validación va antes de publicar
// nada: un reparo sin texto no deja los comentarios a medias.
func (s *Service) SubmitBatch(ctx context.Context, p conv.Project, jigdProject string, tx uint64, actor conv.Actor, state, body string) (int, error) {
	body = strings.TrimSpace(body)
	switch state {
	case BatchComment, BatchOK, BatchConcern:
	default:
		return 0, ErrBatchState
	}
	if state == BatchConcern && body == "" {
		return 0, ErrNeedBody
	}
	if len(body) > conv.MaxBody {
		return 0, conv.ErrTooLong
	}
	if _, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNoLand
	} else if err != nil {
		return 0, err
	}
	if state == BatchOK { // antes de publicar nada: sobre lo propio no hay visto bueno
		if own, err := s.OwnChange(ctx, p, tx, actor); err != nil {
			return 0, err
		} else if own {
			return 0, ErrOwnChange
		}
	}
	if state != BatchComment { // el tope, antes de publicar nada: la revisión no se queda a medias
		if err := s.conv.Charge(ctx, actor, p.ID, len(body)); err != nil {
			return 0, err
		}
	}
	n, err := s.conv.PublishPending(ctx, sub(p, tx), actor, conv.Batch{State: state, Body: body})
	if err != nil {
		return 0, err
	}
	if state == BatchComment {
		if n == 0 {
			return 0, conv.ErrNoPending
		}
		return n, nil
	}
	if _, err := s.Add(conv.Charged(ctx), p, jigdProject, tx, actor, state, body); err != nil {
		return n, err
	}
	return n, nil
}
