package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// Alcance de cada trabajo de la cola en el modo cloud (RLS). Todo trabajo empieza sin ver ninguna organización, parta del
// contexto que parta la cola, y aquí recibe la de su dato. Los que de verdad cruzan organizaciones lo declaran con su porqué
// y corren en mantenimiento. Un tipo que no esté aquí no ve nada (TestCadaTrabajoDeclaraSuAlcance lo delata).

type jobScope struct {
	// arg es el campo de los argumentos con el id del dato, y orgOf la organización de ese id.
	arg   string
	orgOf func(store.Querier, context.Context, uuid.UUID) (uuid.UUID, error)
	// cross dice por qué el trabajo no puede tener una sola organización.
	cross string
	// sinDato dice por qué corre en mantenimiento cuando el id del dato es el cero (el dato no es de ninguna organización).
	sinDato string
}

var jobScopes = map[string]jobScope{
	RefreshTrunkArgs{}.Kind():    {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	BlameFileArgs{}.Kind():       {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	IndexCodeArgs{}.Kind():       {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	IndexSymbolsArgs{}.Kind():    {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	DeliverWebhookArgs{}.Kind():  {arg: "delivery_id", orgOf: store.Querier.OrgOfWebhookDelivery},
	ImportProjectArgs{}.Kind():   {arg: "import_id", orgOf: store.Querier.OrgOfImport},
	MirrorSyncArgs{}.Kind():      {arg: "mirror_id", orgOf: store.Querier.OrgOfMirror},
	MigrateArgs{}.Kind():         {arg: "migration_id", orgOf: store.Querier.OrgOfMigration},
	FanoutArgs{}.Kind():          {arg: "project_id", orgOf: store.Querier.OrgOfProject, sinDato: "aviso de una cuenta, sin proyecto"},
	RegisterWebhookArgs{}.Kind(): {arg: "org_id", orgOf: func(_ store.Querier, _ context.Context, id uuid.UUID) (uuid.UUID, error) { return id, nil }},
	// La organización destino; el origen lo lee RunCopy diciendo por qué.
	CopyArgs{}.Kind(): {arg: "target_org_id", orgOf: func(_ store.Querier, _ context.Context, id uuid.UUID) (uuid.UUID, error) { return id, nil }},

	SweepSpaceArgs{}.Kind():      {cross: "el total de un dueño suma proyectos de varias organizaciones"},
	RefreshAllArgs{}.Kind():      {cross: "pide el refresco de los proyectos de todas las organizaciones"},
	ProjectOrgsArgs{}.Kind():     {cross: "le dice a jig de quién son los proyectos de todas las organizaciones"},
	FlushMailArgs{}.Kind():       {cross: "el correo va por persona, con lo suyo de todas sus organizaciones"},
	SecurityNoticesArgs{}.Kind(): {cross: "los avisos de seguridad son de la cuenta y salen de la auditoría de cualquier organización"},
	PurgeWebhooksArgs{}.Kind():   {cross: "borra entregas viejas de todas las organizaciones"},
	SweepImportsArgs{}.Kind():    {cross: "borra tokens y carpetas vencidas de importaciones y espejos de todas las organizaciones"},
	SweepMigrationsArgs{}.Kind(): {cross: "borra los tokens vencidos de las migraciones de todas las organizaciones"},
	MirrorTickArgs{}.Kind():      {cross: "busca a qué espejos de cualquier organización les toca sincronizar"},
	RescueSilentArgs{}.Kind():    {cross: "devuelve a la cola los trabajos largos sin latido de cualquier organización"},
	ExpireCIArgs{}.Kind():        {cross: "repasa en todas las organizaciones quién responde por cada política de CI"},
	PurgeTrashArgs{}.Kind():      {cross: "busca lo borrado vencido en todas las organizaciones; cada fila se elimina con la suya"},
	SweepOrphansArgs{}.Kind():    {cross: "busca en todas las organizaciones lo que quedó sin trabajo que lo mueva"},
}

// jobContext devuelve el contexto con el que corre un trabajo de tipo kind con esos argumentos.
func jobContext(ctx context.Context, q store.Querier, kind string, args []byte) (context.Context, error) {
	none := rls.WithOrgs(ctx)
	sc, ok := jobScopes[kind]
	switch {
	case !ok:
		slog.Error("cola: tipo de trabajo sin alcance declarado; corre sin ver ninguna organización", "tipo", kind)
		return none, nil
	case sc.cross != "":
		return rls.Maintenance(ctx, "cola: "+sc.cross), nil
	}
	var m map[string]json.RawMessage
	var id uuid.UUID
	if err := json.Unmarshal(args, &m); err != nil {
		return none, river.JobCancel(fmt.Errorf("argumentos ilegibles de %s: %w", kind, err))
	}
	if err := json.Unmarshal(m[sc.arg], &id); err != nil {
		return none, river.JobCancel(fmt.Errorf("%s sin %s: %w", kind, sc.arg, err))
	}
	if id == uuid.Nil && sc.sinDato != "" {
		return rls.Maintenance(ctx, "cola: "+sc.sinDato), nil
	}
	org, err := sc.orgOf(q, rls.Maintenance(ctx, "cola: de qué organización es el dato del trabajo"), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return none, nil // el dato ya no existe: el trabajo lo verá así y se cierra como siempre
	case err != nil:
		return none, err
	}
	return rls.WithOrg(ctx, org), nil
}

// scopeMiddleware pone a cada trabajo su alcance antes de trabajarlo.
type scopeMiddleware struct {
	river.MiddlewareDefaults
	q store.Querier
}

// Work implementa rivertype.WorkerMiddleware.
func (m *scopeMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	scoped, err := jobContext(ctx, m.q, job.Kind, job.EncodedArgs)
	if err != nil {
		return err
	}
	return doInner(scoped)
}
