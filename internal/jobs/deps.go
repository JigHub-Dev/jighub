package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Dependencias de cada proyecto (internal/deps): se recalculan cuando el índice de rutas avanza y cuando cambia la base de fallos.
// Van en la cola de Código. Si durante una subida los toma la versión anterior, que no los conoce, el repaso los vuelve a pedir.

const (
	depsEvery = 5 * time.Minute
	// depsPerSweep es cuántos proyectos atrasados pide cada repaso.
	depsPerSweep = 200
	// depsMemory: analizar el archivo de bloqueo más grande (20 MiB) más los paquetes y relaciones de un proyecto en el tope. Es
	// tope.MinTotal, lo que cualquier instalación tiene apartado para lo pesado.
	depsMemory = tope.MinTotal
)

// DepsArgs pide poner al día las dependencias de un proyecto.
type DepsArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
}

// Kind identifica el trabajo en la cola.
func (DepsArgs) Kind() string { return "project_deps" }

// InsertOpts evita encolar dos veces lo mismo; lo que se quede atrás lo recoge el repaso.
func (DepsArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueCode, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: 45 * time.Second}, MaxAttempts: 3}
}

type depsWorker struct {
	river.WorkerDefaults[DepsArgs]
	svc *deps.Service
	q   store.Querier
}

func (w *depsWorker) Timeout(*river.Job[DepsArgs]) time.Duration { return 5 * time.Minute }

func (w *depsWorker) Work(ctx context.Context, job *river.Job[DepsArgs]) error {
	ctx, release, err := reserveIndexing(ctx, depsMemory)
	if err != nil {
		return err
	}
	defer release()
	p, err := w.q.GetProjectByID(ctx, job.Args.ProjectID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return river.JobCancel(err)
		}
		return err
	}
	return w.svc.Compute(ctx, p)
}

// DepsSweepArgs busca los proyectos sin calcular, atrasados o calculados con otra base de fallos.
type DepsSweepArgs struct{}

// Kind implementa river.JobArgs.
func (DepsSweepArgs) Kind() string { return "sweep_deps" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (DepsSweepArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type depsSweepWorker struct {
	periodicDefaults[DepsSweepArgs]
	svc *deps.Service
	q   store.Querier
}

func (w *depsSweepWorker) Work(ctx context.Context, _ *river.Job[DepsSweepArgs]) error {
	mark, err := w.svc.SyncMark(ctx)
	if err != nil {
		return err
	}
	ids, err := w.q.ListDepsStale(ctx, store.ListDepsStaleParams{OsvSync: mark, Lim: depsPerSweep})
	if err != nil {
		return err
	}
	for _, id := range ids {
		enqueueDeps(ctx, id)
	}
	return nil
}

// enqueueDeps pide recalcular las dependencias de un proyecto; se llama tras poner al día el índice de rutas.
func enqueueDeps(ctx context.Context, projectID uuid.UUID) {
	rc := river.ClientFromContext[pgx.Tx](ctx)
	if _, err := rc.Insert(ctx, DepsArgs{ProjectID: projectID}, nil); err != nil {
		slog.Warn("no se pudo encolar el cálculo de dependencias", "error", err)
	}
}

func registerDeps(workers *river.Workers, q store.Querier, pool *pgxpool.Pool, jd *jigd.Client, hub *notify.Hub, osv bool) *river.PeriodicJob {
	svc := &deps.Service{Q: q, Pool: pool, JD: jd, Authz: authz.New(q), Hub: hub}
	if osv { // con las descargas apagadas no hay quién atienda la petición
		svc.Want = func(ctx context.Context, ecosystems []string) {
			insertWantOSV(ctx, river.ClientFromContext[pgx.Tx](ctx), ecosystems)
		}
	}
	river.AddWorker(workers, &depsWorker{svc: svc, q: q})
	river.AddWorker(workers, &depsSweepWorker{svc: svc, q: q})
	return river.NewPeriodicJob(river.PeriodicInterval(depsEvery),
		func() (river.JobArgs, *river.InsertOpts) { return DepsSweepArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
