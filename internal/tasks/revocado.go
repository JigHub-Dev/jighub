package tasks

// Qué pasa con la ejecución que tenía una máquina revocada: la que iba a medias queda cancelada y otra igual vuelve a la cola.

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	revokedDetail = "Se revocó la máquina que la corría. Vuelve a la cola en otra ejecución." // idioma: no, se guarda en la base
	requeueDetail = "Sustituye a la que corría una máquina revocada."                         // idioma: no, se guarda en la base
)

// takenAway dice si la máquina que tiene (o tenía) el trabajo está revocada. Con el trabajo todavía suyo basta lo anotado; con
// el trabajo perdido se pregunta además a jig, que es quien lo quita al revocar. Si jig no contesta devuelve el error y la
// ejecución no se toca: no se da por fallida por eso.
func (s *Runs) takenAway(ctx context.Context, run store.TaskRun, st jigd.JobState) (bool, error) {
	var id uuid.UUID
	if run.RunnerID != nil {
		id = *run.RunnerID
	} else if got, ok := runnerID(st.Runner); ok {
		id = got
	} else {
		return false, nil
	}
	r, err := s.q.GetRunner(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || r.RevokedAt.Valid {
		return r.RevokedAt.Valid, err
	}
	if st.State != jigd.JobLost || s.Runners == nil {
		return false, nil
	}
	revoked, err := s.Runners.Check(ctx, r)
	if errors.Is(err, jigd.ErrUnavailable) {
		return false, err
	}
	if err != nil { // jig contestó, pero no se sabe: la máquina queda como perdida
		slog.WarnContext(ctx, "tareas: no se pudo saber si la máquina está revocada", "runner", r.ID, "error", err)
		return false, nil
	}
	return revoked, nil
}

// requeue cancela la ejecución que tenía una máquina revocada y pone otra igual en la cola, las dos cosas a la vez: o no pasa
// nada o no se pierde. held: jig todavía le tiene el trabajo y hay que cortarlo antes, para que no corran dos.
func (s *Runs) requeue(ctx context.Context, p store.Project, run store.TaskRun, held bool) error {
	if held {
		if err := s.cancelJob(ctx, p, run.JobID); err != nil {
			return err
		}
	}
	var next store.TaskRun
	err := s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockTaskRuns(ctx, p.ID); err != nil {
			return err
		}
		n, err := q.FinishTaskRun(ctx, store.FinishTaskRunParams{ID: run.ID, State: RunCanceled, Detail: revokedDetail,
			Stops: accounts.StoppedRunDetails()})
		if err != nil || n == 0 { // otra petición llegó antes
			return err
		}
		// Ni cuota ni tope de espera: no es una petición nueva, es la misma que no llegó a terminar.
		next, err = q.CreateTaskRun(ctx, store.CreateTaskRunParams{ProjectID: run.ProjectID, Task: run.Task, Tx: run.Tx,
			Fingerprint: run.Fingerprint, Params: run.Params, SecretNames: run.SecretNames, TriggerKind: run.TriggerKind,
			ActorID: run.ActorID, ActorName: run.ActorName, Environment: run.Environment, ReplacesTx: run.ReplacesTx,
			ConcurrencyGroup: run.ConcurrencyGroup, Needs: run.Needs})
		if err != nil {
			return err
		}
		if err := q.SetTaskRunDetail(ctx, store.SetTaskRunDetailParams{ID: next.ID, Detail: requeueDetail}); err != nil {
			return err
		}
		org := p.OrgID
		return audit.Write(ctx, q, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.TaskRunCanceled, ResourceKind: "task_run",
			ResourceID: run.ID.String(), Detail: map[string]any{"project": p.Slug, "task": run.Task, "tx": run.Tx,
				"motivo": "máquina revocada", "nueva": next.ID.String()}}) // idioma: no, se guarda en la base
	})
	if err != nil || next.ID == uuid.Nil {
		return err
	}
	s.ended(ctx, p, run.ID)
	if err := s.dispatch(ctx, p, next, nil); err != nil {
		// Queda anotada: el reloj la vuelve a enviar.
		slog.WarnContext(ctx, "tareas: la que vuelve a la cola no llegó a jig", "ejecución", next.ID, "error", err)
	}
	return nil
}

// settle pone al día, sin esperar al reloj, una ejecución cuyo buzón se acaba de negar.
func (s *Runs) settle(ctx context.Context, p store.Project, run store.TaskRun) {
	if err := s.follow(authz.AsSystem(context.WithoutCancel(ctx)), p, run); err != nil {
		slog.WarnContext(ctx, "tareas: no se pudo poner al día la ejecución", "ejecución", run.ID, "error", err)
	}
}
