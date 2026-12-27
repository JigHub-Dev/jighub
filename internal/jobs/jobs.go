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

// Cuándo un trabajo merece cola propia y cuándo va a la común (QueueCommon). Cada puesto de una cola es una conexión a la base
// que la web deja de tener: lo normal es la común.
//
//   - Cola propia solo si alguien espera delante (una persona o un agente mirando: correo de la cuenta, avisos, autoría,
//     refresco, índice, copiar, unir), si no puede esperar detrás de nada (revocar accesos) o si dura horas o frena a los
//     demás de forma que ni un turno lo arregla (migrar, webhooks, auditoría).
//   - A la de largos (QueueLong), los envíos a git y lo de fondo que puede pasar de diez minutos; va también en tiposLargos.
//   - A la común, lo del reloj, los repasos y lo que se pide de vez en cuando y puede tardar unos segundos más. Lo largo que
//     alguien espera (preparar o meter un archivo) va en ella y toma el turnoLargo, para dejar un puesto a los cortos.
//   - Al juntar o quitar una cola, su nombre va a colasJuntadas, o lo que quede encolado no lo hace nadie.
//
// Un tipo de trabajo nuevo va en una cola que la versión anterior no atienda, o se despliega en dos pasos (primero quien lo
// trabaja, después quien lo encola): durante una subida la versión vieja comparte las colas, gasta un intento en un tipo que no
// conoce y su rescate lo descarta. La común la atienden todas: en ella, un tipo nuevo sin dos pasos solo vale si un periódico
// o un repaso lo vuelve a pedir.
const (
	QueueMail = "correo"
	QueueCode = "codigo"
	// QueueNotices reparte los eventos a avisos y webhooks.
	QueueNotices = "avisos"
)

// Puestos de cada cola. Cada puesto usa como mucho una conexión a la base a la vez: TestLasColasCabenEnElPool vigila que todas
// menos las de webhooks y de auditoría (que envían sin conexión tomada) dejen conexiones del pool libres para la web.
const (
	commonWorkers  = 2 // uno puede estar en un trabajo largo (turnoLargo); el otro queda para los cortos
	noticeWorkers  = 2
	mailWorkers    = 2
	codeWorkers    = 2
	refreshWorkers = 1
	longWorkers    = 1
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

// refreshTimeout cubre un repaso con mucho atraso (una importación recién hecha); River cortaría al minuto.
const refreshTimeout = 10 * time.Minute

// Timeout implementa river.Worker.
func (*refreshTrunkWorker) Timeout(*river.Job[RefreshTrunkArgs]) time.Duration { return refreshTimeout }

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
	queuePool  *pgxpool.Pool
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
	cuts           CutSender
	scimGroups     ScimGroupCompleter
	bell           bool
}

// bellPoll es cada cuánto pregunta River por cada cola cuando el timbre (internal/timbre) avisa de todo lo que se puede trabajar:
// solo es la red por si se pierde un aviso. Sin timbre, cada segundo, lo suyo.
const bellPoll = time.Minute

// WithQueuePool da a River un pool propio (db.ForQueue) para su tabla; los trabajos siguen con el de New.
func WithQueuePool(p *pgxpool.Pool) Option { return func(o *options) { o.queuePool = p } }

// WithBell dice que el timbre está en marcha en este proceso.
func WithBell() Option { return func(o *options) { o.bell = true } }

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
	largo := &turnoLargo{}
	gate := &compuerta{pool: pool, issuer: o.issuer}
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
		periodic = append(periodic, registerSecurityNotices(workers, gate, o.hub, pool, q, o.queueSweep))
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
		periodic = append(periodic, registerAutomations(workers, gate, o.automations))
	}
	indexQ := settled{q}
	river.AddWorker(workers, &refreshTrunkWorker{q: indexQ, jd: jd, cards: community.New(pool, q), secrets: o.secrets != nil})
	if o.secrets != nil {
		river.AddWorker(workers, &scanSecretsWorker{q: indexQ, svc: o.secrets})
	}
	river.AddWorker(workers, &refreshAllWorker{q: q})
	periodic = append(periodic, registerMarkerWatch(workers, gate, q, pool, jd))
	periodic = append(periodic, registerPathWatch(workers, gate, q, pool))
	periodic = append(periodic, registerCodeWatch(workers, gate, q, pool, jd))
	periodic = append(periodic, registerSearchWatch(workers, gate, q, pool, jd))
	periodic = append(periodic, registerNotes(workers, pool, jd))
	registerCodigo(workers, indexQ, jd)
	periodic = append(periodic, registerCIExpiry(workers, gate, q))
	if o.access != nil {
		periodic = append(periodic, registerAccessExpiry(workers, gate, o.access, o.limits))
	}
	if o.inactive != nil {
		periodic = append(periodic, registerInactiveAccountsJob(workers, o.inactive))
	}
	if o.scimGroups != nil {
		periodic = append(periodic, registerScimGroups(workers, o.scimGroups))
	}
	registerBusqueda(workers, indexQ, pool, jd)
	registerRevocation(workers, pool, jd, o.cuts) // revocar_jigd.go
	periodic = append(periodic, registerDeps(workers, indexQ, pool, jd, o.hub, o.osv != nil))
	if o.issuer != "" {
		periodic = append(periodic, registerProjectOrgs(workers, gate, q, jd, o.issuer))
	}
	if o.freezes != nil {
		periodic = append(periodic, registerFreezeSync(workers, gate, o.freezes))
	}
	if o.deployTick != nil {
		periodic = append(periodic, registerDeploymentTick(workers, gate, o.deployTick))
	}
	if o.webhooks != nil {
		periodic = append(periodic, registerWebhooks(workers, o.webhooks)...)
	}
	if o.audit != nil {
		periodic = append(periodic, registerAudit(workers, gate, o.audit))
	}
	if o.onboarding != nil {
		periodic = append(periodic, registerSweep(workers, o.onboarding))
		periodic = append(periodic, registerPushMirrors(workers, gate, o.onboarding)...)
	}
	if o.space != nil && o.space.Enforced() {
		periodic = append(periodic, registerSpace(workers, o.space, pool)...)
	}
	queues := map[string]river.QueueConfig{}
	maxImports := max(o.maxImports, 1)
	for _, l := range QueueLimits(o.maxIndexing) {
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
	}
	if o.backporter != nil { // comparte la cola de «unir cuando pase» (llevar_al_unir.go)
		periodic = append(periodic, registerBackports(workers, o.backporter))
		queues[QueueAutoMerge] = river.QueueConfig{MaxWorkers: AutoMergeQueueLimit().MaxWorkers}
	}
	if o.tasks != nil {
		periodic = append(periodic, registerTasks(workers, gate, o.tasks)...)
	}
	if o.exports != nil {
		periodic = append(periodic, registerExports(workers, o.exports, largo))
	}
	if o.projectExports != nil {
		periodic = append(periodic, registerProjectExports(workers, o.projectExports, largo))
	}
	if o.deletions != nil {
		periodic = append(periodic, registerScheduledDeletions(workers, o.deletions))
	}
	if o.publishes != nil {
		periodic = append(periodic, registerScheduledReleases(workers, gate, o.publishes))
	}
	if o.loads != nil {
		periodic = append(periodic, registerLoads(workers, o.loads, largo))
	}
	if o.push != nil {
		periodic = append(periodic, registerPush(workers, gate, o.push, pool))
	}
	if o.osv != nil {
		periodic = append(periodic, registerOSV(workers, o.osv))
	}
	if o.updateURL != "" {
		periodic = append(periodic, registerUpdateCheck(workers, pool, o.updateURL))
	}
	periodic = append(periodic, registerOrphans(workers, pool, o.webhooks != nil, o.migrations != nil))
	periodic = append(periodic, registerUsageMeter(workers, pool))       // medicion_de_uso.go
	periodic = append(periodic, registerPurgeIdempotency(workers, pool)) // idempotencia.go
	ap := &apartados{}
	river.AddWorker(workers, &rescueSilentWorker{pool: pool, ap: ap})
	periodic = append(periodic, river.NewPeriodicJob(river.PeriodicInterval(revisarCada),
		func() (river.JobArgs, *river.InsertOpts) { return RescueSilentArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))
	poll := river.FetchPollIntervalDefault
	if o.bell {
		poll = bellPoll
	}
	queuePool := o.queuePool
	if queuePool == nil {
		queuePool = pool
	}
	rc, err := river.NewClient(riverpgxv5.New(queuePool), &river.Config{
		FetchPollInterval: poll,
		// El registro JSON de jighub (con nivel Info): River cuenta ahí cuándo arranca, se detiene o pierde la base.
		Logger:  slog.New(sinSaltos{slog.Default().With("componente", "river").Handler()}),
		Queues:  queues,
		Workers: workers,
		// Los terminados bien solo los miran quien pidió una copia (su página) y ventanas de minutos; los descartados se guardan 7 días.
		CompletedJobRetentionPeriod: 2 * time.Hour,
		// Cada trabajo corre con la organización de su dato (alcance.go); sin esto verían la instalación entera.
		Middleware: []rivertype.Middleware{&scopeMiddleware{q: q}, &latidoMiddleware{pool: pool, ap: ap}, &cutMiddleware{stopping: o.stopping}},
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

// QueueLimits son las colas de jighub que están siempre (copiar, unir y migrar solo con su opción).
func QueueLimits(maxIndexing int) []QueueLimit {
	return []QueueLimit{
		{Name: QueueCommon, MaxWorkers: commonWorkers, RunningWindow: time.Hour}, // preparar un archivo tarda hasta exportTimeout
		{Name: QueueIndex, MaxWorkers: max(maxIndexing, 1), RunningWindow: 15 * time.Minute},
		{Name: QueueWebhooks, MaxWorkers: webhookWorkers, RunningWindow: 15 * time.Minute, ByAttempts: true},
		{Name: QueueRefresh, MaxWorkers: refreshWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueMail, MaxWorkers: mailWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueCode, MaxWorkers: codeWorkers, RunningWindow: time.Hour}, // la descarga de OSV tarda hasta osvTimeout (osv.go)
		{Name: QueueNotices, MaxWorkers: noticeWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueAudit, MaxWorkers: auditWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueRevoke, MaxWorkers: revokeWorkers, RunningWindow: 15 * time.Minute},
		{Name: QueueLong, MaxWorkers: longWorkers, RunningWindow: time.Hour}, // un envío a git tarda hasta 45 min
	}
}
