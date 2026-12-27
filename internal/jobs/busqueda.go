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
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Trabajo de la búsqueda de texto: indexa el contenido de los archivos del tronco (internal/codesearch).

// IndexCodeArgs pide indexar los archivos de texto de la versión `Tx` del tronco de un proyecto. Tip marca el trabajo que sigue a la
// punta (guarda hasta dónde va el índice y limpia lo que sobra); sin él es un @N que alguien pidió mirar y no toca nada más.
type IndexCodeArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
	Tx        uint64    `json:"tx"`
	Tip       bool      `json:"tip,omitempty"`
}

// Kind identifica el trabajo en la cola.
func (IndexCodeArgs) Kind() string { return "index_code" }

// QueueIndex es la cola de la indexación: los demás proyectos esperan en la base, sin ocupar a los trabajadores de la cola general.
const QueueIndex = "indexar"

// InsertOpts evita indexar dos veces el mismo @N a la vez. Un @N que ya está indexado no cuesta casi nada volver a recorrerlo.
func (IndexCodeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueIndex, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: 5 * time.Minute}, MaxAttempts: 5}
}

// indexCodeBudget es lo que, como mucho, trabaja una ejecución; si no termina, River la reintenta y sigue donde quedó.
const indexCodeBudget = 10 * time.Minute

type indexCodeWorker struct {
	river.WorkerDefaults[IndexCodeArgs]
	q  store.Querier
	db codesearch.DB
	jd *jigd.Client
}

// Timeout: sin él River corta a su minuto por omisión y un proyecto grande (miles de archivos) falla y reintenta con espera creciente.
func (w *indexCodeWorker) Timeout(*river.Job[IndexCodeArgs]) time.Duration {
	return indexCodeBudget + time.Minute
}

func (w *indexCodeWorker) Work(ctx context.Context, job *river.Job[IndexCodeArgs]) error {
	if authz.DiskFull() { // el índice es derivado y ocupa base de datos: espera a que haya sitio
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
	ix := &codesearch.Indexer{DB: w.db, Jigd: w.jd, Tip: job.Args.Tip}
	sweep := false
	if job.Args.Tip {
		// Una punta que ya no es la última la limpia el trabajo de la nueva: con la vieja se borraría de más.
		trunk, err := w.q.GetIndexState(ctx, p.ID)
		if err != nil { // sin saber cuál es la última punta no se limpia
			return err
		}
		if uint64(trunk.IndexedTip) > job.Args.Tx {
			return nil
		}
		if sweep, err = ix.SweepDue(ctx, p.ID, job.Args.Tx); err != nil {
			return err
		}
		if st, err := codesearch.StateOf(ctx, w.db, p.ID); err == nil && st.Tx >= job.Args.Tx && job.Args.Tx > 1 && !sweep { // @1 se vuelve a mirar: `jig push` lo sustituye
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, indexCodeBudget)
	defer cancel()
	snap, done, err := codesearch.Read(ctx, w.jd, p.ID, jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs), p.JigdProject, job.Args.Tx)
	if errors.Is(err, codesearch.ErrListTooBig) { // reintentar daría lo mismo
		slog.Warn("índice de texto: el proyecto no cabe", "proyecto", p.Slug, "@N", job.Args.Tx)
		if sweep { // no se puede buscar en él: lo que guarde de antes sobra
			if _, serr := ix.Sweep(ctx, p.ID, &codesearch.Snapshot{Tx: job.Args.Tx}); serr != nil {
				return serr
			}
		}
		return river.JobCancel(err)
	}
	if err != nil {
		return err
	}
	defer done()
	if sweep { // antes de indexar: así lo que sobra deja sitio
		n, err := ix.Sweep(ctx, p.ID, snap)
		if err != nil {
			return err
		}
		if n > 0 {
			slog.Info("índice de texto limpiado", "proyecto", p.Slug, "contenidos borrados", n)
		}
	}
	pr, err := ix.Ensure(ctx, p.ID, p.JigdProject, snap)
	if err != nil {
		return err
	}
	if !pr.Done() {
		return errors.New("quedan archivos por indexar; se reintenta") // idioma: no
	}
	if !job.Args.Tip {
		return nil
	}
	if err := codesearch.SetState(ctx, w.db, p.ID, codesearch.State{Tx: job.Args.Tx, Files: pr.Files, Omitted: pr.Omitted.Total()}); err != nil {
		return err
	}
	slog.Info("índice de texto al día", "proyecto", p.Slug, "@N", job.Args.Tx, "archivos", pr.Files, "omitidos", pr.Omitted.Total(), "fuera del tope", pr.Left)
	return nil
}

// EnqueueIndexCode encola indexar un @N (idempotente mientras otro igual espera o corre).
func EnqueueIndexCode(ctx context.Context, rc *river.Client[pgx.Tx], args IndexCodeArgs) error {
	_, err := rc.Insert(ctx, args, nil)
	return err
}

// enqueueIndexTip encola indexar la punta del tronco. Se llama tras refrescar el índice del tronco; si el índice ya llega a la punta,
// el trabajo termina al instante.
func enqueueIndexTip(ctx context.Context, q store.Querier, p store.Project) error {
	st, err := q.GetIndexState(ctx, p.ID)
	if err != nil || st.IndexedTip <= 0 {
		return nil
	}
	return EnqueueIndexCode(ctx, river.ClientFromContext[pgx.Tx](ctx), IndexCodeArgs{ProjectID: p.ID, Tx: uint64(st.IndexedTip), Tip: true})
}

// EnqueueIndexMissing pide el índice de texto de la punta de un proyecto que no lo tiene (lo usa la búsqueda entre proyectos).
// Con el índice del tronco aún sin armar no hay punta que pedir: ya llegará con su refresco.
func EnqueueIndexMissing(ctx context.Context, q store.Querier, rc *river.Client[pgx.Tx], p store.Project) error {
	st, err := q.GetIndexState(rls.WithOrg(ctx, p.OrgID), p.ID)
	if err != nil || st.IndexedTip <= 0 {
		return nil
	}
	return EnqueueIndexCode(ctx, rc, IndexCodeArgs{ProjectID: p.ID, Tx: uint64(st.IndexedTip), Tip: true})
}

// registerBusqueda da de alta el trabajo de indexación del texto.
func registerBusqueda(workers *river.Workers, q store.Querier, pool *pgxpool.Pool, jd *jigd.Client) {
	river.AddWorker(workers, &indexCodeWorker{q: q, db: pool, jd: jd})
}
