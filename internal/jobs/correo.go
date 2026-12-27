package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/caducidad"
	"jighub/internal/candado"
	"jighub/internal/notify"
)

// FlushMailArgs reparte por correo las notificaciones pendientes (inmediatas y resúmenes). Corre cada minuto.
type FlushMailArgs struct{}

// Kind identifica el trabajo en la cola.
func (FlushMailArgs) Kind() string { return "flush_notification_mail" }

// InsertOpts: la cola del correo.
func (FlushMailArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueMail) }

// plazoPasada es lo que puede durar una pasada de correo. Con un SMTP lento pasa de largo el minuto que River da por omisión;
// lo que no salga queda pendiente para la siguiente.
const plazoPasada = 10 * time.Minute

// tandaCorreo es lo que dura una tanda antes de dejar sitio a la siguiente: cada pasada empieza por lo de seguridad, así un
// atraso grande de resúmenes no lo retiene. Se corta entre un correo y otro; lo que falte queda pendiente.
const tandaCorreo = time.Minute

type flushMailWorker struct {
	periodicDefaults[FlushMailArgs]
	m    *notify.Mailer
	pool *pgxpool.Pool
}

// Timeout implementa river.Worker.
func (w *flushMailWorker) Timeout(*river.Job[FlushMailArgs]) time.Duration { return plazoPasada }

// Work hace una pasada, salvo que ya haya otra en marcha (aquí o en otra réplica): las dos leerían los mismos pendientes y
// cada correo saldría dos veces. Si algún correo no salió, el trabajo falla: no consta como completado, reintenta y, si sigue,
// queda descartado y avisa.
func (w *flushMailWorker) Work(ctx context.Context, _ *river.Job[FlushMailArgs]) error {
	return candado.ASolas(ctx, w.pool, "jighub:correo", func(ctx context.Context) error {
		m, failed := w.m.Copia(), 0
		m.Status = w.pool
		var last error
		if send := w.m.Transport; send != nil {
			m.Transport = func(to, subject, body, unsubscribe, hilo string) error {
				err := send(to, subject, body, unsubscribe, hilo)
				// La dirección que se rechaza no se vuelve a intentar: no es un fallo que arregle repetir la pasada.
				if err != nil && !notify.Definitivo(err) {
					failed, last = failed+1, err
				}
				return err
			}
		}
		// Lo revocado o renovado desde que se anotó el aviso no sale.
		if err := caducidad.Settle(ctx, w.pool, time.Now()); err != nil {
			slog.Warn("correo: no se pudieron cerrar los avisos de caducidad", "error", err)
		}
		tanda, cancel := context.WithTimeout(ctx, tandaCorreo)
		defer cancel()
		n, err := m.Flush(tanda)
		if n > 0 {
			slog.Info("correo de avisos enviado", "correos", n)
		}
		if err != nil && ctx.Err() == nil && tanda.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
			err = nil // se acabó la tanda, no el trabajo
		}
		if err == nil && failed > 0 {
			err = fmt.Errorf("%d correos no salieron; el último: %w", failed, last) // idioma: no
		}
		return err
	})
}
