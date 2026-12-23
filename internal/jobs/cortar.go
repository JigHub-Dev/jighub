package jobs

import (
	"context"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Al apagarse, River no cancela el contexto de lo que corre hasta que vence el plazo de drenado. Lo que solo repasa o calcula
// algo derivado, y se vuelve a pedir solo, no tiene por qué terminar: con un sitio grande una pasada dura más que el plazo y el
// apagado lo gasta entero. Se corta en cuanto el proceso empieza a apagarse y queda aplazado sin gastar intento: lo toma el
// proceso que releva. Lo que pidió una persona (migrar, copiar, exportar, cargar, unir) y lo que envía algo fuera sí espera.
var cortables = map[string]bool{
	SweepSpaceArgs{}.Kind():          true,
	RefreshAllArgs{}.Kind():          true,
	RefreshTrunkArgs{}.Kind():        true,
	IndexCodeArgs{}.Kind():           true,
	IndexSymbolsArgs{}.Kind():        true,
	BlameFileArgs{}.Kind():           true,
	DepsArgs{}.Kind():                true,
	DepsSweepArgs{}.Kind():           true,
	ScanSecretsArgs{}.Kind():         true,
	RestackSweepArgs{}.Kind():        true,
	BackportSweepArgs{}.Kind():       true,
	SweepOrphansArgs{}.Kind():        true,
	PurgeTrashArgs{}.Kind():          true,
	PurgeWebhooksArgs{}.Kind():       true,
	SweepImportsArgs{}.Kind():        true,
	SweepMigrationsArgs{}.Kind():     true,
	SweepExportsArgs{}.Kind():        true,
	SweepProjectExportsArgs{}.Kind(): true,
	SweepLoadsArgs{}.Kind():          true,
	CleanTasksArgs{}.Kind():          true,
	ProjectOrgsArgs{}.Kind():         true,
	FreezeSyncArgs{}.Kind():          true,
	MeterUsageArgs{}.Kind():          true,
	PurgeIdempotencyArgs{}.Kind():    true,
	ExpireCIArgs{}.Kind():            true,
	RetireAccessArgs{}.Kind():        true,
	MarkerWatchArgs{}.Kind():         true,
	PathWatchArgs{}.Kind():           true,
	CodeWatchArgs{}.Kind():           true,
	SearchWatchArgs{}.Kind():         true,
	NotesArgs{}.Kind():               true,
	SyncOSVArgs{}.Kind():             true,
}

// WithStopping pasa el contexto que termina cuando el proceso empieza a apagarse.
func WithStopping(ctx context.Context) Option { return func(o *options) { o.stopping = ctx } }

type cutMiddleware struct {
	river.MiddlewareDefaults
	stopping context.Context
}

// Work implementa rivertype.WorkerMiddleware.
func (m *cutMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	if m.stopping == nil || !cortables[job.Kind] {
		return doInner(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(m.stopping, cancel)()
	err := doInner(ctx)
	if err != nil && m.stopping.Err() != nil {
		return river.JobSnooze(0)
	}
	return err
}
