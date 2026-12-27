package webhooks

// Reenviar de una vez lo que no llegó: cuando el receptor estuvo caído, sin ir entrega por entrega. Gasta el mismo cupo que
// reenviar a mano (cupo.go), así que una tanda es como mucho de MaxManualPerMinute.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrOff dice que la tanda no sale porque el webhook está apagado o en pausa. Reenviar una sola entrega sí se puede.
var ErrOff = idioma.NuevoError(textos.EnjambreParteReenviarApagado)

// MaxFailedScan es cuántas fallidas se miran de una vez: con más, Remaining es un mínimo.
const MaxFailedScan = 100

// FailedBatch es lo que hizo (o haría) una tanda.
type FailedBatch struct {
	// Sent son las entregas nuevas; en un simulacro, las fallidas que irían.
	Sent []Delivery
	// Remaining son las fallidas que quedan sin reenviar; en un simulacro, todas las que hay.
	Remaining int
	// More: hay más de las que se miraron.
	More bool
	// Stopped es ErrTooMany, ErrQueueFull u ErrOff si la tanda se cortó con alguna ya enviada.
	Stopped error
}

// RedeliverFailed vuelve a mandar, de la más vieja a la más nueva, las entregas del webhook que se dieron por perdidas desde
// since y cuyo evento no llegó ni está en camino. Cada una pasa lo mismo que al reenviarla suelta, y además lo que no saldría
// por el límite del agente que creó o redirigió el webhook (passes) ni se cuenta. Pide el webhook encendido. Con dry no manda
// nada. Si no cabe ni la primera, da el mismo error que Redeliver.
func (s *Service) RedeliverFailed(ctx context.Context, hook uuid.UUID, since time.Time, dry bool) (out FailedBatch, err error) {
	rows, err := s.q.ListFailedDeliveries(ctx, store.ListFailedDeliveriesParams{WebhookID: hook,
		Since: pgtype.Timestamptz{Time: since, Valid: true}, MaxRows: MaxFailedScan + 1})
	if err != nil {
		return out, err
	}
	if len(rows) > MaxFailedScan {
		rows, out.More = rows[:MaxFailedScan], true
	}
	visible, err := s.readerSight(ctx, hook) // un agente no cuenta las de proyectos que no ve
	if err != nil {
		return out, err
	}
	limited, err := s.q.GetWebhook(ctx, hook)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	} else if err != nil {
		return out, err
	}
	mine := rows[:0]
	for _, r := range rows {
		ok, err := visible(ctx, r)
		if err == nil && ok {
			ok, err = s.passes(ctx, limited, r.ProjectID, r.EventType)
		}
		if err != nil {
			return out, err
		}
		if ok {
			mine = append(mine, r)
		}
	}
	if off(limited) && len(mine) > 0 { // el simulacro dice lo mismo que la tanda real
		return out, ErrOff
	}
	if dry {
		for _, r := range mine[:min(len(mine), MaxManualPerMinute)] {
			if err := s.withdraw(ctx, &r); err != nil {
				return out, err
			}
			out.Sent = append(out.Sent, deliveryOf(r))
		}
		out.Remaining = len(mine)
		return out, nil
	}
	var notice store.Webhook
	defer func() {
		if notice.ID != uuid.Nil {
			s.noticeOrg(ctx, notice, "reenvió entregas fallidas de") // idioma: no (clave; notify/seguridad.go la traduce)
		}
	}()
	for _, r := range mine {
		if len(out.Sent) == MaxManualPerMinute {
			break
		}
		// Se vuelve a leer en cada una: pudieron apagarlo a media tanda.
		now, err := s.q.GetWebhook(ctx, hook)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, ErrNotFound
		} else if err != nil {
			return out, err
		}
		if off(now) {
			if len(out.Sent) == 0 {
				return out, ErrOff
			}
			out.Stopped = ErrOff
			break
		}
		d, w, agent, err := s.redeliver(ctx, r.ID)
		switch {
		case errors.Is(err, ErrNotFound): // la purgó la limpieza entre tanto
			continue
		case (errors.Is(err, ErrTooMany) || errors.Is(err, ErrQueueFull)) && len(out.Sent) > 0:
			out.Stopped = err
		case err != nil:
			return out, err
		}
		if out.Stopped != nil {
			break
		}
		if agent != uuid.Nil {
			notice = w
		}
		out.Sent = append(out.Sent, d)
	}
	out.Remaining = len(mine) - len(out.Sent)
	return out, nil
}

func off(w store.Webhook) bool { return !w.Active || w.PausedAt.Valid }
