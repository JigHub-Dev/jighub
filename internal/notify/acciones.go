package notify

// Lo que se hace con un aviso propio: hecho, pospuesto, despierto, no leído y guardado. La web («Para mirar»), la API, `jh` y
// /mcp pasan por aquí. Un aviso es una fila de `notifications` (número) o una mención de `conv_notices` (uuid), y todo se
// escribe con la cuenta de su destinatario: el de otro no cambia.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Key nombra un aviso: Mention distinto de cero es una mención; si no, ID es el número del aviso.
type Key struct {
	ID      int64
	Mention uuid.UUID
}

// IsDigest dice si el aviso es un resumen: va aparte y no se cierra con «Marcar todo como hecho».
func IsDigest(kind string) bool {
	return kind == "resumen-tarea" || kind == "digest-seguidos" || kind == "resumen-dia"
}

// Las opciones de «Posponer».
const (
	SnoozeHour     = "1h"
	SnoozeTomorrow = "manana" // mañana a las 9
	SnoozeWeek     = "semana" // el lunes de la semana próxima a las 9
)

// SnoozeAt es cuándo vuelve un aviso pospuesto con esa opción (en la zona horaria del servidor, como las horas de la web).
func SnoozeAt(option string, now time.Time) (time.Time, bool) {
	now = now.Local()
	nine := func(d time.Time) time.Time { return time.Date(d.Year(), d.Month(), d.Day(), 9, 0, 0, 0, d.Location()) }
	switch option {
	case SnoozeHour:
		return now.Add(time.Hour).Truncate(time.Minute), true
	case SnoozeTomorrow:
		return nine(now.AddDate(0, 0, 1)), true
	case SnoozeWeek:
		monday := nine(now.AddDate(0, 0, 1))
		for monday.Weekday() != time.Monday {
			monday = monday.AddDate(0, 0, 1)
		}
		return monday, true
	}
	return time.Time{}, false
}

// Done cierra el aviso (una mención queda leída).
func Done(ctx context.Context, q store.Querier, user uuid.UUID, k Key) error {
	if k.Mention != uuid.Nil {
		return q.MarkNoticeRead(ctx, store.MarkNoticeReadParams{ID: k.Mention, RecipientUserID: &user})
	}
	return q.MarkNotificationDone(ctx, store.MarkNotificationDoneParams{ID: k.ID, UserID: user})
}

// Snooze lo saca de la lista y del contador hasta until. Uno hecho o un resumen no se posponen.
func Snooze(ctx context.Context, q store.Querier, user uuid.UUID, k Key, until time.Time) error {
	at := pgtype.Timestamptz{Time: until, Valid: true}
	if k.Mention != uuid.Nil {
		return q.SnoozeNotice(ctx, store.SnoozeNoticeParams{ID: k.Mention, RecipientUserID: &user, Until: at})
	}
	return q.SnoozeNotification(ctx, store.SnoozeNotificationParams{ID: k.ID, UserID: user, Until: at})
}

// Wake devuelve ahora un aviso pospuesto.
func Wake(ctx context.Context, q store.Querier, user uuid.UUID, k Key) error {
	if k.Mention != uuid.Nil {
		return q.WakeNotice(ctx, store.WakeNoticeParams{ID: k.Mention, RecipientUserID: &user})
	}
	return q.WakeNotification(ctx, store.WakeNotificationParams{ID: k.ID, UserID: user})
}

// Unread vuelve a «nuevo» un aviso visto o cerrado. Un resumen no se reabre.
func Unread(ctx context.Context, q store.Querier, user uuid.UUID, k Key) error {
	if k.Mention != uuid.Nil {
		return q.MarkNoticeUnread(ctx, store.MarkNoticeUnreadParams{ID: k.Mention, RecipientUserID: &user})
	}
	return q.MarkNotificationUnread(ctx, store.MarkNotificationUnreadParams{ID: k.ID, UserID: user})
}

// Save guarda el aviso o lo suelta. Lo hecho y los resúmenes no se guardan.
func Save(ctx context.Context, q store.Querier, user uuid.UUID, k Key, saved bool) error {
	if k.Mention != uuid.Nil {
		return q.SaveNotice(ctx, store.SaveNoticeParams{ID: k.Mention, RecipientUserID: &user, Saved: saved})
	}
	return q.SaveNotification(ctx, store.SaveNotificationParams{ID: k.ID, UserID: user, Saved: saved})
}

// DoneAll cierra esos avisos; lo guardado y lo pospuesto se queda (lo garantizan las consultas).
func DoneAll(ctx context.Context, q store.Querier, user uuid.UUID, keys []Key) error {
	var ids []int64
	var mentions []uuid.UUID
	for _, k := range keys {
		if k.Mention != uuid.Nil {
			mentions = append(mentions, k.Mention)
		} else {
			ids = append(ids, k.ID)
		}
	}
	if len(ids) > 0 {
		if err := q.MarkNotificationsDone(ctx, store.MarkNotificationsDoneParams{UserID: user, Ids: ids}); err != nil {
			return err
		}
	}
	if len(mentions) == 0 {
		return nil
	}
	return q.MarkNoticesReadByIDs(ctx, store.MarkNoticesReadByIDsParams{RecipientUserID: &user, Ids: mentions})
}
