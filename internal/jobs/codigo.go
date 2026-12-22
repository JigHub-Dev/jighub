package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"jighub/internal/authz"
	"jighub/internal/blame"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Trabajos de la experiencia de Código: el índice de rutas tocadas y la autoría por línea.

// refreshPaths pone al día el índice de rutas (path_touch) de un proyecto tras refrescar el índice del tronco.
func refreshPaths(ctx context.Context, q store.Querier, jd *jigd.Client, p store.Project) error {
	n, upTo, err := index.RefreshPaths(ctx, q, jd, p, 2000)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("índice de rutas al día", "proyecto", p.Slug, "cambios leídos", n, "hasta", upTo)
	}
	if fixed, err := index.RepairPaths(ctx, q, jd, p); err != nil { // lo que indexó cortado una versión anterior; no frena el resto
		slog.Warn("índice de rutas sin completar", "proyecto", p.Slug, "error", err)
	} else if fixed > 0 {
		slog.Info("índice de rutas completado", "proyecto", p.Slug, "cambios", fixed)
	}
	enqueueSymbols(ctx, p.ID)
	enqueueDeps(ctx, p.ID)
	if _, err := index.RefreshFacets(ctx, q, jd, p); err != nil { // lenguajes y licencia para filtrar Explorar; no frena el resto
		slog.Warn("facetas de Explorar sin calcular", "proyecto", p.Slug, "error", err)
	}
	return enqueueIndexTip(ctx, q, p) // el índice de texto sigue a la punta (busqueda.go)
}

// BlameFileArgs pide calcular la autoría por línea de la versión `Tx` de un archivo (Tx es el @N que la escribió).
type BlameFileArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	Path      string    `json:"path"`
	Tx        uint64    `json:"tx"`
}

// Kind identifica el trabajo en la cola.
func (BlameFileArgs) Kind() string { return "blame_file" }

// InsertOpts evita calcular dos veces lo mismo a la vez; el resultado queda en la base y es inmutable.
func (BlameFileArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueCode, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: time.Minute}, MaxAttempts: 3}
}

type blameFileWorker struct {
	river.WorkerDefaults[BlameFileArgs]
	svc *blame.Service
	q   store.Querier
}

// Timeout: más que lo que puede durar la espera de memoria (tope.Heavy), que si no gastaría los intentos sin calcular nada.
func (*blameFileWorker) Timeout(*river.Job[BlameFileArgs]) time.Duration { return 3 * time.Minute }

func (w *blameFileWorker) Work(ctx context.Context, job *river.Job[BlameFileArgs]) error {
	if authz.DiskFull() { // la autoría guardada es derivada: espera a que haya sitio
		return river.JobSnooze(diskFullWait)
	}
	ctx, release, err := reserveIndexing(ctx, blameMemory)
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
	if _, ok, err := w.svc.Cached(ctx, p, job.Args.Path, job.Args.Tx); err == nil && ok {
		return nil
	}
	if _, err := w.svc.Compute(ctx, p, job.Args.Path, job.Args.Tx); err != nil {
		if errors.Is(err, blame.ErrNotComputable) {
			return river.JobCancel(err)
		}
		return err
	}
	return nil
}

// EnqueueBlame encola el cálculo de autoría de una versión de un archivo (idempotente mientras otro igual espera o corre).
func EnqueueBlame(ctx context.Context, rc *river.Client[pgx.Tx], args BlameFileArgs) error {
	_, err := rc.Insert(ctx, args, nil)
	return err
}

// registerCodigo da de alta los trabajos de Código en el conjunto de workers.
func registerCodigo(workers *river.Workers, q store.Querier, jd *jigd.Client) {
	river.AddWorker(workers, &blameFileWorker{svc: &blame.Service{Q: q, JD: jd}, q: q})
	registerSimbolos(workers, q, jd)
}
