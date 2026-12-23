// Package jobs define los trabajos en segundo plano de jighub sobre River (la cola vive en el mismo PostgreSQL).
package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/auditstream"
	"jighub/internal/automations"
	"jighub/internal/claves"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/espacio"
	"jighub/internal/gallery"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/migrate"
	"jighub/internal/notify"
	"jighub/internal/onboarding"
	"jighub/internal/push"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// RefreshTrunkArgs pide poner al día el índice del tronco de un proyecto.
type RefreshTrunkArgs struct {
	ProjectID uuid.UUID `json:"project_id"`
}

// Kind identifica el trabajo en la cola.
func (RefreshTrunkArgs) Kind() string { return "refresh_trunk_index" }

// QueueRefresh es la cola de los refrescos, para que no retrasen el correo ni lo demás de la cola general.
const QueueRefresh = "refrescar"

// Colas con sitio propio: el correo no espera detrás de nada; el rescate y la reposición de lo perdido, tampoco; y la
// autoría y los símbolos, que piden memoria y pueden esperar minutos, no ocupan los puestos de la cola general.
//
// Un tipo de trabajo nuevo va en una cola que la versión anterior no atienda (o se despliega en dos pasos: primero quien lo
// trabaja, después quien lo encola): durante una subida la versión vieja comparte las colas, gasta un intento en un tipo que no
// conoce y su rescate lo descarta.
const (
	QueueMail = "correo"
	QueueCare = "cuidado"
	QueueCode = "codigo"
	// QueueNotices reparte los eventos a avisos y webhooks.
	QueueNotices = "avisos"
)

// Puestos de cada cola. Cada puesto usa como mucho una conexión a la base a la vez: TestLasColasCabenEnElPool vigila que todas
// menos las de webhooks y de auditoría (que envían sin conexión tomada) dejen conexiones del pool libres para la web.
const (
	defaultWorkers = 1 // solo quedan los del reloj, y lo que deje encolado la versión anterior
	noticeWorkers  = 2
	mailWorkers    = 2
	careWorkers    = 1
	codeWorkers    = 2
	refreshWorkers = 1
	// refreshSlots son los minutos que tarda el repaso de todos los proyectos, hayan cambiado o no.
	refreshSlots = 15
)

// InsertOpts evita duplicar la misma petición mientras otra espera, corre o reintenta. Los reintentos son pocos y cortos
// (periodicDefaults), y uno que falla siempre termina descartado, que es lo que avisa.
func (RefreshTrunkArgs) InsertOpts() river.InsertOpts {
	o := periodicOpts(QueueRefresh)
	o.UniqueOpts.ByArgs = true
	return o
}

// RefreshAllArgs encola el refresco de los proyectos a los que les toca; lo dispara el reloj de River cada minuto.
type RefreshAllArgs struct{}

// Kind identifica el trabajo en la cola.
func (RefreshAllArgs) Kind() string { return "refresh_all_trunks" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RefreshAllArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type refreshTrunkWorker struct {
	periodicDefaults[RefreshTrunkArgs]
	q     store.Querier
	jd    *jigd.Client
	cards gallery.Cards
	// secrets pide revisar claves filtradas tras cada repaso (claves.go).
	secrets bool
}

func (w *refreshTrunkWorker) Work(ctx context.Context, job *river.Job[RefreshTrunkArgs]) error {
	p, err := w.q.GetProjectByID(ctx, job.Args.ProjectID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return river.JobCancel(err)
		}
		return err
	}
	err = w.refresh(ctx, p)
	if w.secrets {
		enqueueSecrets(ctx, p.ID) // no depende del índice: un fallo suyo no deja sin revisar
	}
	// La tarjeta de la galería del inicio se rehace aunque el índice falle: un proyecto sin índice también tiene la suya.
	if _, gerr := gallery.Refresh(ctx, w.q, w.cards, w.jd, p); gerr != nil {
		slog.Warn("tarjeta de la galería sin calcular del todo", "proyecto", p.Slug, "error", gerr)
	}
	return err
}

// refresh pone al día el índice del tronco y lo que cuelga de él.
func (w *refreshTrunkWorker) refresh(ctx context.Context, p store.Project) error {
	added, tip, err := index.Refresh(ctx, w.q, w.jd, p)
	if err != nil {
		return err
	}
	if added > 0 {
		slog.Info("índice del tronco al día", "proyecto", p.Slug, "añadidos", added, "punta", tip)
	}
	return refreshPaths(ctx, w.q, w.jd, p)
}

type refreshAllWorker struct {
	periodicDefaults[RefreshAllArgs]
	q store.Querier
}

func (w *refreshAllWorker) Work(ctx context.Context, _ *river.Job[RefreshAllArgs]) error {
	ids, err := w.q.ListProjectsToRefresh(ctx, store.ListProjectsToRefreshParams{Slots: refreshSlots, Slot: int32(time.Now().Unix() / 60 % refreshSlots)})
	if err != nil || len(ids) == 0 {
		return err
	}
	params := make([]river.InsertManyParams, len(ids))
	for i, id := range ids {
		params[i] = river.InsertManyParams{Args: RefreshTrunkArgs{ProjectID: id}}
	}
	_, err = river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params)
	return err
}

// Option ajusta lo opcional de New.
type Option func(*options)

type options struct {
	stopping   context.Context // termina cuando el proceso empieza a apagarse (cortar.go)
	mailer     *notify.Mailer
	webhooks   *webhooks.Service
	onboarding *onboarding.Service
	migrations *migrate.Service
	hub        *notify.Hub
	space      *espacio.Service
	secrets    *claves.Service
	access     AccessExpirer
	limits     LimitAnnouncer
	purge      *conv.Service
	copies     Copier
	autoMerge  AutoMerger
	affected   AffectedNoticer
	restacker  Restacker
	backporter Backporter
	reminder   ReviewReminder
	osv        OSVSyncer
	exports    IssueExporter
	loads      IssueLoader
	deletions  DeletionRunner
	publishes  ReleasePublisher // versiones programadas (publicar_programadas.go)

	projectExports ProjectExporter
	automations    *automations.Service
	push           *push.Service
	tasks          TaskClock
	maxImports     int
	maxIndexing    int
	issuer         string // el `iss` de jighub; vacío: sin repaso de organizaciones
	audit          *auditstream.Service
	updateURL      string // vacía: no se pregunta por versiones nuevas
	queueSweep     QueueSweeper
	freezes        FreezeSyncer
	deployTick     DeploymentTicker
	inactive       InactiveRetirer
}

// WithWebhooks activa la entrega de webhooks y la depuración de su historial.
func WithWebhooks(s *webhooks.Service) Option { return func(o *options) { o.webhooks = s } }

// WithMailer activa el envío periódico de avisos por correo. Sin él (o con el correo sin configurar) los avisos solo van a la web.
func WithMailer(m *notify.Mailer) Option { return func(o *options) { o.mailer = m } }

// settled es el Querier de los trabajos que indexan lo de jig: una fila en duda o desligada no existe para ellos.
type settled struct{ store.Querier }

func (s settled) GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error) {
	p, err := s.Querier.GetProjectByID(ctx, id)
	if err == nil && (p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil) {
		return p, pgx.ErrNoRows
	}
	return p, err
}

// New crea el cliente de River con sus trabajos. Hay que llamar a Start para que procese.
func New(pool *pgxpool.Pool, q store.Querier, jd *jigd.Client, opts ...Option) (*river.Client[pgx.Tx], error) {
	var o options
	for _, f := range opts {
		f(&o)
	}
	workers := river.NewWorkers()
	periodic := []*river.PeriodicJob{}
	if o.mailer != nil && o.mailer.Cfg.Enabled() {
		river.AddWorker(workers, &flushMailWorker{m: o.mailer, pool: pool})
		periodic = append(periodic, river.NewPeriodicJob(
			river.PeriodicInterval(time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return FlushMailArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: false},
		))
	}
	if o.hub != nil {
		river.AddWorker(workers, &fanoutWorker{hub: o.hub})
		periodic = append(periodic, registerSecurityNotices(workers, o.hub, pool, q, o.queueSweep))
		periodic = append(periodic, registerExpiryNotices(workers, o.hub, pool))
		periodic = append(periodic, registerAccessReviewReminders(workers, o.hub, pool))
		periodic = append(periodic, registerStallAlerts(workers, q, jd, o.hub))
	}
	if o.reminder != nil {
		periodic = append(periodic, registerReviewReminders(workers, o.reminder))
	}
	if o.purge != nil {
		periodic = append(periodic, registerPurge(workers, o.purge, q))
	}
	if o.automations != nil {
		periodic = append(periodic, registerAutomations(workers, o.automations))
	}
	indexQ := settled{q}
	river.AddWorker(workers, &refreshTrunkWorker{q: indexQ, jd: jd, cards: community.New(pool, q), secrets: o.secrets != nil})
	if o.secrets != nil {
		river.AddWorker(workers, &scanSecretsWorker{q: indexQ, svc: o.secrets})
	}
	river.AddWorker(workers, &refreshAllWorker{q: q})
	periodic = append(periodic, registerMarkerWatch(workers, q, pool, jd))
	periodic = append(periodic, registerPathWatch(workers, q, pool))
	periodic = append(periodic, registerCodeWatch(workers, q, pool, jd))
	periodic = append(periodic, registerSearchWatch(workers, q, pool, jd))
	periodic = append(periodic, registerNotes(workers, pool, jd))
	registerCodigo(workers, indexQ, jd)
	periodic = append(periodic, registerCIExpiry(workers, q))
	if o.access != nil {
		periodic = append(periodic, registerAccessExpiry(workers, o.access, o.limits))
	}
	if o.inactive != nil {
		periodic = append(periodic, registerInactiveAccountsJob(workers, o.inactive))
	}
	registerBusqueda(workers, indexQ, pool, jd)
	periodic = append(periodic, registerDeps(workers, indexQ, pool, jd, o.hub))
	if o.issuer != "" {
		periodic = append(periodic, registerProjectOrgs(workers, q, jd, o.issuer))
	}
	if o.freezes != nil {
		periodic = append(periodic, registerFreezeSync(workers, o.freezes))
	}
	if o.deployTick != nil {
		periodic = append(periodic, registerDeploymentTick(workers, o.deployTick))
	}
	if o.webhooks != nil {
		periodic = append(periodic, registerWebhooks(workers, o.webhooks)...)
	}
	if o.audit != nil {
		periodic = append(periodic, registerAudit(workers, o.audit))
	}
	if o.onboarding != nil {
		periodic = append(periodic, registerSweep(workers, o.onboarding))
		periodic = append(periodic, registerPushMirrors(workers, o.onboarding)...)
	}
	if o.space != nil && o.space.Enforced() {
		periodic = append(periodic, registerSpace(workers, o.space, pool)...)
	}
	queues := map[string]river.QueueConfig{}
	maxImports := max(o.maxImports, 1)
	for _, l := range QueueLimits(o.onboarding != nil, o.maxIndexing) {
		queues[l.Name] = river.QueueConfig{MaxWorkers: l.MaxWorkers}
	}
	if o.migrations != nil {
		periodic = append(periodic, registerMigrations(workers, o.migrations)...)
		queues[QueueMigrate] = river.QueueConfig{MaxWorkers: maxImports}
	}
	if o.copies != nil {
		river.AddWorker(workers, &copyWorker{c: o.copies})
		queues[QueueCopy] = river.QueueConfig{MaxWorkers: CopyQueueLimit().MaxWorkers}
	}
	if o.autoMerge != nil {
		river.AddWorker(workers, &autoMergeWorker{m: o.autoMerge})
		queues[QueueAutoMerge] = river.QueueConfig{MaxWorkers: AutoMergeQueueLimit().MaxWorkers}
	}
	if o.affected != nil {
		river.AddWorker(workers, &affectedNoticeWorker{n: o.affected})
	}
	if o.restacker != nil {
		periodic = append(periodic, registerRestacks(workers, o.restacker))
		queues[QueueRestack] = river.QueueConfig{MaxWorkers: RestackQueueLimit().MaxWorkers}
	}
	if o.backporter != nil { // comparte la cola de «unir cuando pase» (llevar_al_unir.go)
		periodic = append(periodic, registerBackports(workers, o.backporter))
		queues[QueueAutoMerge] = river.QueueConfig{MaxWorkers: AutoMergeQueueLimit().MaxWorkers}
	}
	if o.tasks != nil {
		periodic = append(periodic, registerTasks(workers, o.tasks)...)
		queues[QueueTasks] = river.QueueConfig{MaxWorkers: TaskQueueLimit().MaxWorkers}
	}
	turns := &orgTurns{}
	if o.exports != nil {
		periodic = append(periodic, registerExports(workers, o.exports, turns))
		queues[QueueExport] = river.QueueConfig{MaxWorkers: ExportQueueLimit().MaxWorkers}
	}
	if o.projectExports != nil {
		periodic = append(periodic, registerProjectExports(workers, o.projectExports, turns))
		queues[QueueExport] = river.QueueConfig{MaxWorkers: ExportQueueLimit().MaxWorkers}
	}
	if o.deletions != nil {
		periodic = append(periodic, registerScheduledDeletions(workers, o.deletions))
	}
	if o.publishes != nil {
		periodic = append(periodic, registerScheduledReleases(workers, o.publishes))
	}
	if o.loads != nil {
		periodic = append(periodic, registerLoads(workers, o.loads, turns))
		queues[QueueExport] = river.QueueConfig{MaxWorkers: ExportQueueLimit().MaxWorkers}
	}
	if o.push != nil {
		periodic = append(periodic, registerPush(workers, o.push, pool))
	}
	if o.osv != nil {
		periodic = append(periodic, registerOSV(workers, o.osv))
	}
	if o.updateURL != "" {
		periodic = append(periodic, registerUpdateCheck(workers, pool, o.updateURL))
	}
	periodic = append(periodic, registerOrphans(workers, pool, o.webhooks != nil, o.migrations != nil))
	periodic = append(periodic, registerUsageMeter(workers, pool)) // medicion_de_uso.go
	river.AddWorker(workers, &rescueSilentWorker{pool: pool})
	periodic = append(periodic, river.NewPeriodicJob(river.PeriodicInterval(revisarCada),
		func() (river.JobArgs, *river.InsertOpts) { return RescueSilentArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		// El registro JSON de jighub (con nivel Info): River cuenta ahí cuándo arranca, se detiene o pierde la base.
		Logger:  slog.Default().With("componente", "river"),
		Queues:  queues,
		Workers: workers,
		// Cada trabajo corre con la organización de su dato (alcance.go); sin esto verían la instalación entera.
		Middleware: []rivertype.Middleware{&scopeMiddleware{q: q}, &latidoMiddleware{pool: pool}, &cutMiddleware{stopping: o.stopping}},
		PeriodicJobs: append(periodic,
			river.NewPeriodicJob(
				river.PeriodicInterval(time.Minute),
				func() (river.JobArgs, *river.InsertOpts) { return RefreshAllArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true},
			),
		),
	})
	if err == nil && o.hub != nil {
		o.hub.SetOutbox(pool, fanoutQueue{client: rc}) // desde aquí cada evento se guarda con su trabajo
	}
	return rc, err
}

// QueueLimit describe una cola: cuántos trabajos corre a la vez y cuánto puede llevar corriendo uno legítimo (lo usa la sonda
// de atasco del supervisor para no confundir un trabajo largo con uno zombi).
type QueueLimit struct {
	Name          string
	MaxWorkers    int
	RunningWindow time.Duration
	// ByAttempts: en esta cola lo normal es esperar con puestos libres (hay topes por dueño); solo está atascada si no se
	// intentó nada de ella.
	ByAttempts bool
}

// WithMaxImports fija cuántas migraciones corren a la vez (una si no se usa). Es por proceso: mientras se actualiza jighub
// puede haber el doble.
func WithMaxImports(n int) Option { return func(o *options) { o.maxImports = n } }

// WithMaxIndexing fija cuántos proyectos indexa la cola a la vez (uno si no se usa); codesearch.SetMaxIndexing pone el mismo
// tope a lo que indexan las páginas.
func WithMaxIndexing(n int) Option { return func(o *options) { o.maxIndexing = n } }

// QueueLimits son las colas de jighub. push añade la de envíos a repositorios externos (la usa el servicio de onboarding).
func QueueLimits(push bool, maxIndexing int) []QueueLimit {
	l := []QueueLimit{
		{Name: river.QueueDefault, MaxWorkers: defaultWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueIndex, MaxWorkers: max(maxIndexing, 1), RunningWindow: 15 * time.Minute},
		{Name: QueueWebhooks, MaxWorkers: webhookWorkers, RunningWindow: 15 * time.Minute, ByAttempts: true},
		{Name: QueueRefresh, MaxWorkers: refreshWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueMail, MaxWorkers: mailWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueCare, MaxWorkers: careWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueCode, MaxWorkers: codeWorkers, RunningWindow: time.Hour}, // la descarga de OSV tarda hasta osvTimeout (osv.go)
		{Name: QueueNotices, MaxWorkers: noticeWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueAudit, MaxWorkers: auditWorkers, RunningWindow: 15 * time.Minute},
	}
	if push {
		l = append(l, QueueLimit{Name: QueuePush, MaxWorkers: pushWorkers, RunningWindow: time.Hour})
	}
	return l
}
