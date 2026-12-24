package jobs

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Índice de símbolos (internal/symbols): indexa las versiones vigentes de los archivos de código que todavía no lo están.

// IndexSymbolsArgs pide indexar los archivos de un proyecto. Tx es el @N hasta el que se indexa; 0 es hasta donde llega el
// índice de rutas (la punta del tronco que jighub ya leyó).
type IndexSymbolsArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	Tx        uint64    `json:"tx,omitempty"`
}

// Kind identifica el trabajo en la cola.
func (IndexSymbolsArgs) Kind() string { return "index_symbols" }

// InsertOpts evita encolar dos veces lo mismo mientras otro espera o corre.
func (IndexSymbolsArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueCode, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: 45 * time.Second}, MaxAttempts: 3}
}

const (
	symbolsPerRun = 1500
	symbolsBudget = 40 * time.Second
	// Lo derivado de versiones viejas se repasa como mucho una vez por hora y proyecto, por tandas.
	pruneEvery   = time.Hour
	pruneBatch   = 500
	pruneBatches = 20
)

type indexSymbolsWorker struct {
	river.WorkerDefaults[IndexSymbolsArgs]
	svc *symbols.Service
	q   store.Querier
	// pruned: cuándo repasó este proceso por última vez cada proyecto.
	pruned sync.Map
}

// pruneDerived retira los símbolos y la autoría de versiones que ya no son la vigente (PruneSymbolVersions y PruneBlameCache).
func pruneDerived(ctx context.Context, q store.Querier, project uuid.UUID) error {
	for range pruneBatches {
		n, err := q.PruneSymbolVersions(ctx, store.PruneSymbolVersionsParams{ProjectID: project, Lim: pruneBatch})
		if err != nil {
			return err
		}
		if n < pruneBatch {
			break
		}
	}
	for range pruneBatches {
		n, err := q.PruneBlameCache(ctx, store.PruneBlameCacheParams{ProjectID: project, Lim: pruneBatch})
		if err != nil {
			return err
		}
		if n < pruneBatch {
			break
		}
	}
	return nil
}

// prune repasa lo derivado del proyecto si hace tiempo que no; un fallo no impide indexar.
func (w *indexSymbolsWorker) prune(ctx context.Context, project uuid.UUID) {
	if at, ok := w.pruned.Load(project); ok && time.Since(at.(time.Time)) < pruneEvery {
		return
	}
	if err := pruneDerived(ctx, w.q, project); err != nil {
		slog.Warn("no se pudo retirar lo derivado de versiones viejas", "proyecto", project, "error", err)
		return
	}
	w.pruned.Store(project, time.Now())
}

func (w *indexSymbolsWorker) Timeout(*river.Job[IndexSymbolsArgs]) time.Duration {
	return 4 * time.Minute // la espera de memoria y lo que indexa
}

func (w *indexSymbolsWorker) Work(ctx context.Context, job *river.Job[IndexSymbolsArgs]) error {
	if job.Args.Tx == 0 { // el pedido tras cada cambio; antes de mirar el disco, que esto libera sitio
		w.prune(ctx, job.Args.ProjectID)
	}
	if authz.DiskFull() { // el índice de símbolos es derivado y ocupa base de datos: espera a que haya sitio
		return river.JobSnooze(diskFullWait)
	}
	ctx, release, err := reserveIndexing(ctx, indexingMemory)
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
	tx := job.Args.Tx
	if tx == 0 {
		st, err := w.q.GetIndexState(ctx, p.ID)
		if err != nil || st.TouchTip <= 0 {
			return nil // todavía no hay índice de rutas: el próximo refresco lo vuelve a pedir
		}
		tx = uint64(st.TouchTip)
	}
	n, left, err := w.svc.IndexPending(ctx, p, tx, symbolsPerRun, symbolsBudget)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("índice de símbolos al día", "proyecto", p.Slug, "archivos", n, "faltan", left, "hasta", tx)
	}
	if left > 0 && n > 0 {
		return river.JobSnooze(2 * time.Second)
	}
	return nil
}

// enqueueSymbols pide indexar la punta de un proyecto; se llama tras poner al día el índice de rutas.
func enqueueSymbols(ctx context.Context, projectID uuid.UUID) {
	rc := river.ClientFromContext[pgx.Tx](ctx)
	if _, err := rc.Insert(ctx, IndexSymbolsArgs{ProjectID: projectID}, nil); err != nil {
		slog.Warn("no se pudo encolar el índice de símbolos", "error", err)
	}
}

// EnqueueSymbols pide indexar los archivos de @tx de un proyecto (idempotente mientras otro igual espera o corre).
func EnqueueSymbols(ctx context.Context, rc *river.Client[pgx.Tx], projectID uuid.UUID, tx uint64) error {
	_, err := rc.Insert(ctx, IndexSymbolsArgs{ProjectID: projectID, Tx: tx}, nil)
	return err
}

func registerSimbolos(workers *river.Workers, q store.Querier, jd *jigd.Client) {
	river.AddWorker(workers, &indexSymbolsWorker{svc: &symbols.Service{Q: q, JD: jd}, q: q})
}
