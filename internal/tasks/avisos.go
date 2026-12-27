package tasks

// Lo que las ejecuciones cuentan a las personas. Aquí se decide cuándo; a quién y con qué texto, en la web (avisos_tareas.go),
// que engancha OnHold, OnDecision y OnEnd a los avisos. Quien pidió una tarea que espera queda anotado para contarle qué se decidió.

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// askerKind es el prefijo con que task_marks guarda quién pidió una tarea que espera aprobación.
const askerKind = "pide:"

// held cuenta que d espera aprobación. asker es quien la pidió; nil: iba a salir sola.
func (s *Runs) held(ctx context.Context, p store.Project, d Definition, tx uint64, h Hold, asker *uuid.UUID) {
	if asker != nil {
		if err := s.q.AddTaskAsker(ctx, store.AddTaskAskerParams{ProjectID: p.ID, Task: d.Name, UserID: *asker, Tx: int64(tx)}); err != nil {
			slog.WarnContext(ctx, "tareas: no se pudo anotar quién la pidió", "proyecto", p.Slug, "tarea", d.Name, "error", err)
		}
	}
	if s.OnHold != nil {
		s.OnHold(ctx, p, d, h, asker)
	}
}

// unaccepted cuenta la espera de una tarea cuya definición nadie tiene aceptada. Sola solo se cuenta donde la aprobación cubre
// el código (hay secretos); pedida a mano, siempre, porque alguien la está esperando.
func (s *Runs) unaccepted(ctx context.Context, p store.Project, d Definition, tx uint64, asker *uuid.UUID) error {
	h, err := s.Clearance(ctx, p, d, tx)
	if err != nil {
		return err
	}
	if !h.Waiting() {
		if asker == nil {
			return nil
		}
		h.waits(func(ctx context.Context) string { return textos.EntregaANadieAcepto.T(ctx, d.Name) })
	}
	s.held(ctx, p, d, tx, h, asker)
	return nil
}

// decided cuenta lo que una persona decidió sobre una tarea a quienes la habían pedido, y los olvida.
func (s *Runs) decided(ctx context.Context, p store.Project, task string, approved bool, by authz.Actor) {
	ctx = context.WithoutCancel(ctx)
	marks, err := s.q.TakeTaskAskers(ctx, store.TakeTaskAskersParams{ProjectID: p.ID, Task: task})
	if err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo leer quién la había pedido", "proyecto", p.Slug, "tarea", task, "error", err)
	}
	var askers []uuid.UUID
	for _, m := range marks {
		if id, err := uuid.Parse(strings.TrimPrefix(m, askerKind)); err == nil {
			askers = append(askers, id)
		}
	}
	if s.OnDecision != nil {
		s.OnDecision(ctx, p, task, approved, by, askers)
	}
}

// Automatic dice si la ejecución salió sola: nadie la lanzó.
func Automatic(run store.TaskRun) bool {
	return run.TriggerKind != TriggerManual && run.TriggerKind != TriggerRepeat
}

// Failed dice si el estado final es un fallo. Cancelarla no lo es.
func Failed(state string) bool { return state == RunFailed || state == RunExpired || state == RunLost }

// ended cuenta cómo acabó una ejecución. No poder contarlo no cambia cómo acabó.
func (s *Runs) ended(ctx context.Context, p store.Project, id uuid.UUID) {
	if s.OnEnd == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	run, err := s.q.GetTaskRun(ctx, id)
	if err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo releer la ejecución para avisar", "ejecución", id, "error", err)
		return
	}
	streak := false
	if Automatic(run) && Failed(run.State) {
		before, err := s.q.PreviousAutoTaskRunState(ctx, store.PreviousAutoTaskRunStateParams{ProjectID: p.ID, Task: run.Task, ID: run.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			slog.WarnContext(ctx, "tareas: no se pudo mirar la anterior", "ejecución", id, "error", err)
		}
		streak = err == nil && Failed(before)
	}
	s.OnEnd(ctx, p, run, streak)
}

// Unaccept retira la aceptación de una tarea. Para quien la estaba esperando es la negativa.
func (s *Runs) Unaccept(ctx context.Context, actor authz.Actor, p store.Project, task, ip string) error {
	if err := s.Secrets.Unaccept(ctx, actor, p, task, ip); err != nil {
		return err
	}
	s.decided(ctx, p, task, false, actor)
	return nil
}
