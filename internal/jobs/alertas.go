package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Correo a quien administra cuando falla algo que importa, para instalaciones sin Prometheus. Lo revisa el trabajo de avisos
// de seguridad (avisos.go): no estrena tipo de trabajo, que durante una actualización la versión anterior descartaría. Cada
// problema tiene su fila en instance_settings: el valor dice si sigue abierto y updated_at cuándo salió el último correo.

const (
	alertBackupLate   = "alerta:respaldo_atrasado"
	alertBackupFailed = "alerta:respaldo_fallido"
	alertDisk         = "alerta:disco"
	alertJobs         = "alerta:trabajos"
	// backupNever guarda desde cuándo no consta ningún respaldo: una instalación recién hecha aún no ha tenido ocasión.
	backupNever = "alerta:sin_respaldo_desde"

	backupGrace = 26 * time.Hour
	diskFullAt  = 80
)

// BackupState es lo que dice la carpeta de estado de los respaldos (la misma lectura que /admin/respaldos).
type BackupState struct {
	Known         bool // hay carpeta de estado
	Last          time.Time
	Late          bool // el último completo es viejo
	Failed        bool // el último intento no terminó bien
	RestoreFailed bool
}

// AlertMail envía un correo (*notify.Mailer).
type AlertMail interface {
	Deliver(ctx context.Context, class notify.Class, to, subject, body string) error
}

// AdminAlerts revisa lo que puede fallar y escribe a la administración. Como mucho un correo al día por problema, y uno por
// semana mientras siga igual.
type AdminAlerts struct {
	Pool    *pgxpool.Pool
	Q       store.Querier
	Mail    AlertMail
	BaseURL string
	Backups func(now time.Time) BackupState // nil: no se miran
	// DiskUsed da el porcentaje de disco ocupado. nil: ya avisa internal/espacio por el tope de la instalación.
	DiskUsed func() (int, error)
	Now      func() time.Time
}

// WithAdminAlerts activa esos correos. Con nil no hay ninguno.
func WithAdminAlerts(a *AdminAlerts) Option { return func(o *options) { o.alerts = a } }

type adminAlert struct {
	key           string
	open          bool
	subject, body string
}

// Check mira cada problema y avisa de los que toque. El fallo de uno no tapa a los demás.
func (a *AdminAlerts) Check(ctx context.Context) error {
	if a == nil {
		return nil
	}
	now := time.Now()
	if a.Now != nil {
		now = a.Now()
	}
	var failed []error
	var found []adminAlert
	if a.Backups != nil {
		if b := a.Backups(now); b.Known {
			late, err := a.backupLate(ctx, now, b)
			if err != nil {
				failed = append(failed, err)
			} else {
				found = append(found, late)
			}
			found = append(found, backupFailed(b))
		}
	}
	if a.DiskUsed != nil {
		if pct, err := a.DiskUsed(); err != nil {
			failed = append(failed, fmt.Errorf("medir el disco: %w", err))
		} else {
			found = append(found, adminAlert{key: alertDisk, open: pct >= diskFullAt, subject: fmt.Sprintf("el disco está al %d %%", pct),
				body: fmt.Sprintf("El disco donde jighub guarda sus datos está al %d %%. Amplíalo o libera espacio antes de que se llene.", pct)})
		}
	}
	if al, err := a.discarded(ctx, now); err != nil {
		failed = append(failed, err)
	} else {
		found = append(found, al)
	}
	for _, al := range found {
		if err := a.tell(ctx, now, al); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", al.key, err))
		}
	}
	return errors.Join(failed...)
}

func (a *AdminAlerts) backupLate(ctx context.Context, now time.Time, b BackupState) (adminAlert, error) {
	al := adminAlert{key: alertBackupLate, open: b.Late, subject: "el respaldo está atrasado",
		body: "El último respaldo completo es del " + b.Last.UTC().Format("2006-01-02 15:04") + " UTC. Mira " + a.BaseURL +
			"/admin/respaldos y el registro del respaldo."}
	if !b.Last.IsZero() {
		_, err := a.Pool.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, backupNever)
		return al, err
	}
	if _, err := a.Pool.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
		backupNever, strconv.FormatInt(now.Unix(), 10)); err != nil {
		return al, err
	}
	var value string
	if err := a.Pool.QueryRow(ctx, `SELECT value FROM instance_settings WHERE key = $1`, backupNever).Scan(&value); err != nil {
		return al, err
	}
	since, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return al, err
	}
	al.open = now.Sub(time.Unix(since, 0)) >= backupGrace
	al.body = "No consta ningún respaldo completo. Mira " + a.BaseURL + "/admin/respaldos y el registro del respaldo."
	return al, nil
}

func backupFailed(b BackupState) adminAlert {
	var what []string
	if b.Failed {
		what = append(what, "El último intento de respaldo no terminó bien.")
	}
	if b.RestoreFailed {
		what = append(what, "La última restauración de prueba falló.")
	}
	return adminAlert{key: alertBackupFailed, open: len(what) > 0, subject: "el respaldo ha fallado",
		body: strings.Join(what, " ") + " El motivo está en el registro del respaldo."}
}

// discarded cuenta por tipo lo descartado en el último día. Las entregas de webhooks fallan por culpa de quien las recibe. No
// lleva argumentos ni errores: pueden nombrar a personas.
func (a *AdminAlerts) discarded(ctx context.Context, now time.Time) (adminAlert, error) {
	al := adminAlert{key: alertJobs, subject: "hay trabajos de fondo descartados"}
	rows, err := a.Pool.Query(ctx, `SELECT kind, count(*) FROM river_job WHERE state = 'discarded' AND queue <> $1 AND finalized_at > $2
		GROUP BY kind ORDER BY kind`, QueueWebhooks, now.Add(-24*time.Hour))
	if err != nil {
		return al, err
	}
	var lines strings.Builder
	var kind string
	var n int64
	if _, err := pgx.ForEachRow(rows, []any{&kind, &n}, func() error {
		fmt.Fprintf(&lines, "- %s: %d\n", kind, n)
		return nil
	}); err != nil {
		return al, err
	}
	al.open = lines.Len() > 0
	al.body = "Trabajos que agotaron sus intentos en las últimas 24 horas:\n\n" + lines.String() +
		"\nMíralos y reinténtalos con `jighub admin colas`."
	return al, nil
}

// tell envía el correo de un problema abierto si toca, o lo da por cerrado.
func (a *AdminAlerts) tell(ctx context.Context, now time.Time, al adminAlert) error {
	if !al.open {
		// updated_at no se toca: si vuelve antes de un día desde el último correo, espera.
		_, err := a.Pool.Exec(ctx, `UPDATE instance_settings SET value = '' WHERE key = $1 AND value <> ''`, al.key)
		return err
	}
	admins, err := a.Q.ListInstanceAdminMails(ctx)
	if err != nil || len(admins) == 0 {
		return err
	}
	// El turno se toma antes de enviar y en una sola sentencia.
	tag, err := a.Pool.Exec(ctx, `INSERT INTO instance_settings (key, value, updated_at) VALUES ($1, 'abierto', $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
		WHERE instance_settings.updated_at <= excluded.updated_at - interval '7 days'
			OR (instance_settings.value = '' AND instance_settings.updated_at <= excluded.updated_at - interval '1 day')`, al.key, now)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	host := a.BaseURL
	if u, err := url.Parse(host); err == nil && u.Host != "" {
		host = u.Host
	}
	body := al.body + "\n\nMientras siga igual, este aviso se repite una vez por semana.\n"
	sent := 0
	var failed error
	for _, to := range admins {
		switch err := a.Mail.Deliver(ctx, notify.ClassSecurity, to, "jighub: "+al.subject+" en "+host, body); {
		case err == nil:
			sent++
		case errors.Is(err, notify.ErrMailOff), notify.Definitivo(err):
		default:
			failed = err
		}
	}
	if sent > 0 || failed == nil {
		return nil
	}
	// No salió a nadie: se suelta el turno para la vuelta siguiente.
	if _, err := a.Pool.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, al.key); err != nil {
		return err
	}
	if errors.Is(failed, notify.ErrDailyLimit) || errors.Is(failed, notify.ErrEspera) {
		return nil
	}
	return failed
}

// checkAdmins no hace fallar el trabajo que lo lleva: repetirlo entero no arregla nada.
func checkAdmins(ctx context.Context, a *AdminAlerts) {
	if err := a.Check(ctx); err != nil {
		slog.WarnContext(ctx, "avisos a la administración: no se pudieron revisar", "error", err)
	}
}
