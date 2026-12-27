package congelacion

// Ventanas que se repiten cada semana («los viernes de 18:00 al lunes a las 8:00», lo que en GitLab es un periodo con cron).
// De cada serie hay una sola ventana sin acabar: al terminar, la pasada de la cola pone la siguiente 168 horas después y le
// pasa la repetición. Todo lo demás (puerta, pases, jig) la trata como una ventana cualquiera, y quitarla acaba la serie.

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

// MaxWeekly es lo que puede durar una que se repite: deja un día al menos entre una y la siguiente.
const MaxWeekly = 6 * 24 * time.Hour

// Repeat pone la ventana siguiente de cada serie cuya ventana acabó. Si la cola estuvo parada más de una semana, salta a la
// primera que aún no ha acabado.
func (s *Service) Repeat(ctx context.Context) error {
	ctx = rls.Maintenance(ctx, "repetir las ventanas de congelación semanales") // idioma: no (etiqueta interna de la base)
	rows, err := s.db().Query(ctx, `WITH done AS (
  UPDATE freeze_windows SET repeat_weekly = false
  WHERE repeat_weekly AND cancelled_at IS NULL AND ends_at <= $1
  RETURNING project_id, trunk, starts_at, ends_at, reason, exempt, created_by, org_freeze, org_freeze_org
), following AS (
  SELECT done.*, make_interval(hours => 168 * (floor(extract(epoch FROM ($1::timestamptz - ends_at)) / 604800)::int + 1)) AS jump FROM done
)
INSERT INTO freeze_windows (project_id, trunk, starts_at, ends_at, reason, exempt, created_by, repeat_weekly, org_freeze, org_freeze_org)
SELECT project_id, trunk, starts_at + jump, ends_at + jump, reason, exempt, created_by, true, org_freeze, org_freeze_org FROM following
ON CONFLICT DO NOTHING
RETURNING project_id, id, trunk, starts_at, ends_at, reason`, s.Now().UTC())
	if err != nil {
		return fmt.Errorf("congelaciones semanales: %w", err) // idioma: no (error interno)
	}
	type next struct {
		Project, Window uuid.UUID
		Trunk           string
		Starts, Ends    time.Time
		Reason          string
	}
	put, err := pgx.CollectRows(rows, pgx.RowToStructByPos[next])
	if err != nil {
		return fmt.Errorf("congelaciones semanales: %w", err) // idioma: no (error interno)
	}
	for _, p := range put {
		s.changed(ctx, p.Project, Window{ID: p.Window, Trunk: p.Trunk, Starts: p.Starts, Ends: p.Ends, Reason: p.Reason, Weekly: true}, "", false)
	}
	return nil
}
