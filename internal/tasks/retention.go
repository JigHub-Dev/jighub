package tasks

// Cuánto se guardan las ejecuciones de un proyecto (con su registro) y los archivos que dejan. Lo cambia una persona que
// administra; el reloj borra lo que pasa del plazo (Runs.Clean).

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Plazos en días: lo que hay sin elegir nada y lo máximo que se puede pedir.
const (
	DefaultRunDays  = 90
	DefaultFileDays = 14
	MaxRunDays      = 365
	MaxFileDays     = 90
)

// ErrRetention: los días pedidos no valen.
var ErrRetention error = retentionError{}

type retentionError struct{}

func (retentionError) Error() string {
	return textos.EntregaERetencion.T(textos.EntregaAES(), MaxRunDays, MaxFileDays)
}

// Mensaje es Error en el idioma de ctx.
func (retentionError) Mensaje(ctx context.Context) string {
	return textos.EntregaERetencion.T(ctx, MaxRunDays, MaxFileDays)
}

// Retention son los plazos de un proyecto.
type Retention struct {
	RunDays  int `json:"run_days"`
	FileDays int `json:"file_days"`
}

// Retention son los plazos del proyecto. Quien llama comprueba que quien pregunta puede verlo.
func (s *Secrets) Retention(ctx context.Context, project uuid.UUID) (Retention, error) {
	row, err := s.q.GetTaskRetention(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return Retention{DefaultRunDays, DefaultFileDays}, nil
	}
	if err != nil {
		return Retention{}, err
	}
	return Retention{int(row.RunDays), int(row.FileDays)}, nil
}

// SetRetention cambia los plazos. Solo una persona que administra, con su sesión: acortarlos borra.
func (s *Secrets) SetRetention(ctx context.Context, actor authz.Actor, p store.Project, r Retention, ip string) error {
	if !s.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	if r.RunDays < 1 || r.RunDays > MaxRunDays || r.FileDays < 1 || r.FileDays > MaxFileDays || r.FileDays > r.RunDays {
		return ErrRetention
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		by := actor.ID
		if err := q.UpsertTaskRetention(ctx, store.UpsertTaskRetentionParams{ProjectID: p.ID, RunDays: int32(r.RunDays),
			FileDays: int32(r.FileDays), UpdatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, event(p, actor, audit.TaskRetentionSet, "task_retention", p.ID.String(), ip,
			map[string]any{"run_days": r.RunDays, "file_days": r.FileDays}))
	})
}
