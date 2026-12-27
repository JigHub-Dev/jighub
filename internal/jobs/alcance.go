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
	ScanSecretsArgs{}.Kind():     {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	IndexSymbolsArgs{}.Kind():    {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	DepsArgs{}.Kind():            {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	DepsSweepArgs{}.Kind():       {cross: "busca qué proyectos de cualquier organización tienen las dependencias atrasadas"}, // idioma: no: motivo interno de RLS y errores del registro
	DeliverWebhookArgs{}.Kind():  {arg: "delivery_id", orgOf: store.Querier.OrgOfWebhookDelivery},
	PushMirrorArgs{}.Kind():      {arg: "mirror_id", orgOf: store.Querier.OrgOfPushMirror},
	MigrateArgs{}.Kind():         {arg: "migration_id", orgOf: store.Querier.OrgOfMigration},
	ExportIssuesArgs{}.Kind():    {arg: "export_id", orgOf: store.Querier.OrgOfIssueExport},
	LoadIssuesArgs{}.Kind():      {arg: "import_id", orgOf: store.Querier.OrgOfFileImport},
	ExportProjectArgs{}.Kind():   {arg: "export_id", orgOf: store.Querier.OrgOfProjectExport},
	FanoutArgs{}.Kind():          {arg: "project_id", orgOf: store.Querier.OrgOfProject, sinDato: "aviso de una cuenta, sin proyecto"}, // idioma: no: motivo interno de RLS y errores del registro
	RegisterWebhookArgs{}.Kind(): {arg: "org_id", orgOf: func(_ store.Querier, _ context.Context, id uuid.UUID) (uuid.UUID, error) { return id, nil }},
	AuditSendArgs{}.Kind(): {arg: "org_id", orgOf: func(_ store.Querier, _ context.Context, id uuid.UUID) (uuid.UUID, error) { return id, nil },
		sinDato: "destino de la instalación: recibe la auditoría de todas las organizaciones"}, // idioma: no: motivo interno de RLS y errores del registro
	AffectedNoticeArgs{}.Kind(): {cross: "busca en los proyectos que lee quien propone quién usa lo que cambia; en cada uno decide su permiso"}, // idioma: no: motivo interno de RLS y errores del registro
	// La organización destino; el origen lo lee RunCopy diciendo por qué.
	AutoMergeArgs{}.Kind(): {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	BackportArgs{}.Kind():  {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	RestackArgs{}.Kind():   {arg: "project_id", orgOf: store.Querier.OrgOfProject},
	CopyArgs{}.Kind():      {arg: "target_org_id", orgOf: func(_ store.Querier, _ context.Context, id uuid.UUID) (uuid.UUID, error) { return id, nil }},

	StallAlertArgs{}.Kind():            {cross: "busca en todas las organizaciones los enjambres atascados; cada proyecto se mira con la suya"},                                             // idioma: no: motivo interno de RLS y errores del registro
	DeploymentTickArgs{}.Kind():        {cross: "mira los despliegues de todas las organizaciones que ya pueden empezar; cada uno se trabaja con la suya"},                                  // idioma: no: motivo interno de RLS y errores del registro
	RestackSweepArgs{}.Kind():          {cross: "busca en todas las organizaciones las cadenas de propuestas que se quedaron atrás"},                                                        // idioma: no: motivo interno de RLS y errores del registro
	BackportSweepArgs{}.Kind():         {cross: "busca en todas las organizaciones lo que quedó sin llevar a sus troncos"},                                                                  // idioma: no: motivo interno de RLS y errores del registro
	UpdateCheckArgs{}.Kind():           {cross: "la versión publicada es de la instalación: no es de ninguna organización"},                                                                 // idioma: no: motivo interno de RLS y errores del registro
	MeterUsageArgs{}.Kind():            {cross: "mide el uso de todas las organizaciones para facturar"},                                                                                    // idioma: no: motivo interno de RLS y errores del registro
	PurgeIdempotencyArgs{}.Kind():      {cross: "borra las Idempotency-Key caducadas, que son de toda la instalación"},                                                                      // idioma: no: motivo interno de RLS y errores del registro
	SyncOSVArgs{}.Kind():               {cross: "la base de OSV es de la instalación: no es de ninguna organización"},                                                                       // idioma: no: motivo interno de RLS y errores del registro
	AuditTickArgs{}.Kind():             {cross: "busca a qué destinos de auditoría de cualquier organización les toca enviar"},                                                              // idioma: no: motivo interno de RLS y errores del registro
	SweepSpaceArgs{}.Kind():            {cross: "el total de un dueño suma proyectos de varias organizaciones"},                                                                             // idioma: no: motivo interno de RLS y errores del registro
	RefreshAllArgs{}.Kind():            {cross: "pide el refresco de los proyectos de todas las organizaciones"},                                                                            // idioma: no: motivo interno de RLS y errores del registro
	ProjectOrgsArgs{}.Kind():           {cross: "le dice a jig de quién son los proyectos de todas las organizaciones"},                                                                     // idioma: no: motivo interno de RLS y errores del registro
	FreezeSyncArgs{}.Kind():            {cross: "pasa a jig las ventanas de congelación de todas las organizaciones"},                                                                       // idioma: no: motivo interno de RLS y errores del registro
	RevokeJigdArgs{}.Kind():            {cross: "un corte alcanza a una cuenta, que no es de una sola organización"},                                                                        // idioma: no: motivo interno de RLS y errores del registro
	QuarantineJigdArgs{}.Kind():        {cross: "congela en jig un proyecto en cuarentena, que puede tener filas en varias organizaciones"},                                                 // idioma: no: motivo interno de RLS y errores del registro
	FlushMailArgs{}.Kind():             {cross: "el correo va por persona, con lo suyo de todas sus organizaciones"},                                                                        // idioma: no: motivo interno de RLS y errores del registro
	SecurityNoticesArgs{}.Kind():       {cross: "los avisos de seguridad son de la cuenta y salen de la auditoría de cualquier organización"},                                               // idioma: no: motivo interno de RLS y errores del registro
	PurgeWebhooksArgs{}.Kind():         {cross: "borra entregas viejas de todas las organizaciones"},                                                                                        // idioma: no: motivo interno de RLS y errores del registro
	DailyReportArgs{}.Kind():           {cross: "busca en todas las organizaciones los partes diarios a los que les llegó su hora; cada uno se arma con la suya"},                           // idioma: no: motivo interno de RLS y errores del registro
	SweepImportsArgs{}.Kind():          {cross: "borra carpetas vencidas y deshace altas sin terminar de todas las organizaciones"},                                                         // idioma: no: motivo interno de RLS y errores del registro
	SweepMigrationsArgs{}.Kind():       {cross: "borra los tokens vencidos de las migraciones de todas las organizaciones"},                                                                 // idioma: no: motivo interno de RLS y errores del registro
	PushTickArgs{}.Kind():              {cross: "busca qué proyectos de cualquier organización tienen cambios sin enviar a su repositorio externo"},                                         // idioma: no: motivo interno de RLS y errores del registro
	RescueSilentArgs{}.Kind():          {cross: "devuelve a la cola los trabajos largos sin latido de cualquier organización"},                                                              // idioma: no: motivo interno de RLS y errores del registro
	ExpireCIArgs{}.Kind():              {cross: "repasa en todas las organizaciones quién responde por cada política de CI"},                                                                // idioma: no: motivo interno de RLS y errores del registro
	ExpiryNoticesArgs{}.Kind():         {cross: "busca en todas las organizaciones las credenciales que caducan; el aviso es de la cuenta"},                                                 // idioma: no: motivo interno de RLS y errores del registro
	ReviewRemindersArgs{}.Kind():       {cross: "busca en todas las organizaciones las revisiones pendientes y las discusiones que llevan días quietas; cada proyecto se mira con la suya"}, // idioma: no: motivo interno de RLS y errores del registro
	AccessReviewRemindersArgs{}.Kind(): {cross: "busca en todas las organizaciones a cuáles les toca recordar la revisión de accesos a sus dueños"},                                         // idioma: no: motivo interno de RLS y errores del registro
	RetireInactiveArgs{}.Kind():        {cross: "las cuentas son de toda la instalación: busca las inactivas y desactiva cada una"},                                                         // idioma: no: motivo interno de RLS y errores del registro
	CompleteScimGroupsArgs{}.Kind():    {cross: "busca en todas las organizaciones las altas de grupo SCIM que quedaron a medias; cada una se completa con la suya"},                        // idioma: no: motivo interno de RLS y errores del registro
	RetireAccessArgs{}.Kind():          {cross: "busca en todas las organizaciones los accesos y los límites de interacción vencidos; cada uno se trabaja con la suya"},                     // idioma: no: motivo interno de RLS y errores del registro
	TickTasksArgs{}.Kind():             {cross: "sigue y lanza las tareas en runners de todas las organizaciones; cada ejecución se trabaja con la suya"},                                   // idioma: no: motivo interno de RLS y errores del registro
	CleanTasksArgs{}.Kind():            {cross: "borra ejecuciones de tareas vencidas de todas las organizaciones"},                                                                         // idioma: no: motivo interno de RLS y errores del registro
	RunDeletionsArgs{}.Kind():          {cross: "busca los borrados programados vencidos de todas las organizaciones; cada proyecto se borra con la suya"},                                  // idioma: no: motivo interno de RLS y errores del registro
	PublishReleasesArgs{}.Kind():       {cross: "busca las versiones programadas de todas las organizaciones; cada una se publica con la suya"},                                             // idioma: no: motivo interno de RLS y errores del registro
	PurgeTrashArgs{}.Kind():            {cross: "busca lo borrado vencido en todas las organizaciones; cada fila se elimina con la suya"},                                                   // idioma: no: motivo interno de RLS y errores del registro
	SweepOrphansArgs{}.Kind():          {cross: "busca en todas las organizaciones lo que quedó sin trabajo que lo mueva"},                                                                  // idioma: no: motivo interno de RLS y errores del registro
	RunAutomationsArgs{}.Kind():        {cross: "busca las reglas que toca mirar en todas las organizaciones; cada una se aplica con la suya"},                                              // idioma: no: motivo interno de RLS y errores del registro
	SendPushArgs{}.Kind():              {cross: "los avisos al teléfono van por persona; el permiso de cada uno se comprueba antes de enviar"},                                              // idioma: no: motivo interno de RLS y errores del registro
	SweepExportsArgs{}.Kind():          {cross: "borra los archivos vencidos de las exportaciones de todas las organizaciones"},                                                             // idioma: no: motivo interno de RLS y errores del registro
	SweepProjectExportsArgs{}.Kind():   {cross: "borra los archivos vencidos de las exportaciones de proyecto de todas las organizaciones"},                                                 // idioma: no: motivo interno de RLS y errores del registro
	SweepLoadsArgs{}.Kind():            {cross: "borra los archivos subidos y no confirmados de todas las organizaciones"},                                                                  // idioma: no: motivo interno de RLS y errores del registro
	MarkerWatchArgs{}.Kind():           {cross: "mira los marcadores vigilados de todas las organizaciones y avisa a quien lee cada proyecto"},                                              // idioma: no: motivo interno de RLS y errores del registro
	PathWatchArgs{}.Kind():             {cross: "mira las rutas seguidas de todas las organizaciones y avisa a quien lee cada proyecto"},                                                    // idioma: no: motivo interno de RLS y errores del registro
	CodeWatchArgs{}.Kind():             {cross: "sigue las funciones y líneas vigiladas de todas las organizaciones y avisa a quien lee cada proyecto"},                                     // idioma: no: motivo interno de RLS y errores del registro
	SearchWatchArgs{}.Kind():           {cross: "mira las búsquedas guardadas de todas las cuentas; en cada proyecto decide el permiso de la persona"},                                      // idioma: no: motivo interno de RLS y errores del registro
	NotesArgs{}.Kind():                 {cross: "guarda las notas de los cambios de proyectos de todas las organizaciones, para buscar en ellas"},                                           // idioma: no: motivo interno de RLS y errores del registro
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
		return none, river.JobCancel(fmt.Errorf("argumentos ilegibles de %s: %w", kind, err)) // idioma: no: motivo interno de RLS y errores del registro
	}
	if err := json.Unmarshal(m[sc.arg], &id); err != nil {
		return none, river.JobCancel(fmt.Errorf("%s sin %s: %w", kind, sc.arg, err)) // idioma: no: motivo interno de RLS y errores del registro
	}
	if id == uuid.Nil && sc.sinDato != "" {
		return rls.Maintenance(ctx, "cola: "+sc.sinDato), nil
	}
	org, err := sc.orgOf(q, rls.Maintenance(ctx, "cola: de qué organización es el dato del trabajo"), id) // idioma: no: motivo interno de RLS y errores del registro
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
