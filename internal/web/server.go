// Package web es el servidor HTTP de jighub: rutas, sesiones, y las páginas (templ + htmx) con datos reales de jigd.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a-h/templ"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/accounts"
	"jighub/internal/analysis"
	"jighub/internal/aparatos"
	"jighub/internal/api"
	"jighub/internal/apiusage"
	"jighub/internal/arranque"
	"jighub/internal/audit"
	"jighub/internal/auditstream"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/averia"
	"jighub/internal/aviso"
	"jighub/internal/billing"
	"jighub/internal/bitacora"
	"jighub/internal/checks"
	"jighub/internal/claves"
	"jighub/internal/community"
	"jighub/internal/comprobar"
	"jighub/internal/config"
	"jighub/internal/congelacion"
	"jighub/internal/conv"
	"jighub/internal/cortejigd"
	"jighub/internal/cuentas"
	"jighub/internal/db"
	"jighub/internal/deployments"
	"jighub/internal/deps"
	"jighub/internal/espacio"
	"jighub/internal/esperapormi"
	"jighub/internal/estadisticas"
	"jighub/internal/idioma"
	"jighub/internal/imgproxy"
	"jighub/internal/index"
	"jighub/internal/informeuso"
	"jighub/internal/integridad"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/labels"
	"jighub/internal/llaves"
	"jighub/internal/mantenimiento"
	"jighub/internal/md"
	"jighub/internal/migrate"
	"jighub/internal/nombres"
	"jighub/internal/notify"
	"jighub/internal/oauthsrv"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/packages"
	"jighub/internal/parada"
	"jighub/internal/presupuesto"
	"jighub/internal/proposals"
	"jighub/internal/purgados"
	"jighub/internal/push"
	"jighub/internal/quota"
	"jighub/internal/recuerdo"
	"jighub/internal/releases"
	"jighub/internal/resumenrev/cargar"
	"jighub/internal/review"
	"jighub/internal/ritmo"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/salud"
	"jighub/internal/secciones"
	"jighub/internal/secretbox"
	"jighub/internal/sobrecarga"
	"jighub/internal/social"
	"jighub/internal/sponsors"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tapado/desdefuera"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/timbre"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/topesagente"
	"jighub/internal/trafico"
	"jighub/internal/trunks"
	"jighub/internal/twofactor"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
	"jighub/internal/wiki"
)

// Server reúne las dependencias de todas las rutas.
type Server struct {
	attaching      attachSlots     // subidas de adjuntos en marcha por cuenta
	returns        returnMemory    // retornos de entrada externa recién contestados (entrada_repetida.go)
	photos         photoIndex      // qué cuentas tienen foto (foto.go)
	accessMail     *accessMail     // alta y recuperación por correo (puerta.go); nil: sin correo saliente
	img            *imgproxy.Proxy // imágenes externas (README, notas, comentarios)
	codigoRegistro string          // el de la primera cuenta (internal/arranque)
	designKey      []byte          // firma las imágenes de un diseño de perfil sin publicar
	designKeyOld   [][]byte        // las de la clave anterior mientras se rota: solo verifican
	sites          *siteHost       // sitios web de los proyectos (sitios_host.go); nil: la función no existe
	cfg            config.Config
	acerca         acercaEstado  // panel «Acerca de» de la portada (code_acerca.go)
	arboles        arbolesEstado // carpetas ya listadas de cada @N (arbol_lista.go)
	pool           *pgxpool.Pool
	gate           *mantenimiento.Gate // modo de solo lectura
	limits         *ritmo.Live         // límites de peticiones que cambia quien administra (ritmo); nil en pruebas
	announcements  *aviso.Board        // aviso de la instalación (aviso_instalacion.go)
	q              store.Querier
	fuera          func(context.Context, uuid.UUID) bool // no es miembro (internal/tapado)
	auth           *auth.Service
	authz          *authz.Authorizer

	twofactor   *twofactor.Service // segundo factor TOTP (dospasos.go)
	codeLimit   *limiter           // intentos de código por IP: 10 cada 5 minutos
	anonReports *limiter           // reportes sin cuenta por IP y hora (denunciar.go); nil: sin tope

	accounts *accounts.Service
	quota    *quota.Service     // límites de plan (modo cloud); en single no limita nada
	usage    *apiusage.Recorder // uso de la API por token y aplicación
	billing  *billing.Service   // «Plan y facturación»
	tokens   *tokens.Service
	keys     *tokens.Keyring
	exch     *tokens.Exchanger
	freeze   *congelacion.Service // ventanas de congelación (congelacion.go)
	oauth    *oauthsrv.Service    // servidor OAuth 2.1 para aplicaciones de terceros y MCP (oauth.go)
	runners  *runners.Service     // registro de runners de jig (dispositivo.go)
	// agentLimits son los topes por agente (topes_agente.go).
	agentLimits *topesagente.Service
	// waitingCounts guarda medio minuto la cuenta de lo que espera por cada cuenta (espera_posponer.go).
	waitingCounts *esperapormi.Cache
	budgets       *presupuesto.Service
	audit         *audit.Recorder
	api           *api.API
	social        *social.Registry
	jd            *jigd.Client
	cortes        *cortejigd.Cortes // cortes.go
	timbre        *timbre.Timbre    // nil: sin avisos de la base, se pregunta (SetTimbre)
	cache         *cache
	catching      catchUps               // puestas al día del índice que las páginas esperan (indice_espera.go)
	cifras        estadisticas.Guardadas // estadísticas calculadas, un minuto (estadisticas.go)
	org           store.Organization
	limit         *limiter
	// mentionLimit frena las sugerencias de `@` y `#`, por cuenta (autocompletar.go).
	mentionLimit *limiter
	streams      liveState
	vivo         vivoDeps
	leader       func() bool              // este proceso hace el mantenimiento (SetLeader); nil: es el único
	jigNames     atomic.Pointer[[]string] // los proyectos de jig según la última comparación buena
	apagado      apagado                  // drenado al apagarse (apagado.go)
	traffic      *trafico.Counter         // visitas sin volcar (trafico.go); nil: JIGHUB_TRAFFIC=off
	visitas      visitasPorContar         // las de páginas precargadas que aún no se han visto (precarga.go)
	conv         *conv.Service
	wiki         *wiki.Service
	unsubKey     []byte // firma los enlaces de baja del correo (avisos_baja.go)
	unsubDerived []byte // la guardada de la instalación (internal/llaves), para dársela a unsubKey y al correo
	com          *community.Service
	sp           *sponsors.Service // patrocinio simulado (patrocinio.go)
	labels       *labels.Service
	reviews      *review.Service
	props        *proposals.Service // Propuestas (propuestas.go)
	hooks        *webhooks.Service  // webhooks (webhooks.go)
	bridge       webhooks.Bridge
	trunks       *trunks.Service   // Troncos y Marcadores (troncos.go)
	rels         *releases.Service // Versiones (versiones.go)
	pkgs         *packages.Service // Paquetes (paquetes.go)
	issues       *issues.Service
	jobs         *river.Client[pgx.Tx]
	onb          *onboarding.Service  // crear e importar proyectos (proyectos_nuevos.go)
	mig          *migrate.Service     // migrar un repositorio de otro sistema (migrar.go)
	imp          *issueimport.Manager // importar issues de GitHub y GitLab (issues_importar.go)
	impMu        sync.Mutex

	checks *checks.Service // estados de CI sobre un @N (checks.go)

	deploys *deployments.Service // Entornos y despliegues (despliegues.go)
	claves  *claves.Service      // claves filtradas (claves.go)

	edicion edicionEstado // límites de la edición de archivos desde la web (code_edicion.go)
	subida  subidaEstado  // límites de la subida de archivos (code_subir.go)

	descargas descargasPuerta // topes y puestos de las descargas de código (code_descargas.go)

	queuePool *pgxpool.Pool // el de la cola (SetQueuePool, operacion.go); nil si no hay
	queueUp   func() bool   // estado del supervisor de la cola (SetQueueHealth, operacion.go); nil si no hay supervisor
	vigia     *salud.Vigia  // comprobaciones de la instalación (SetHealth, operacion.go); nil: sin vigilancia

	support func(context.Context) string // informe de soporte (SetSupportReport, soporte.go)

	integrity func(context.Context) integridad.Informe // SetIntegrity, integridad.go

	mailTest func(context.Context, string) []comprobar.Resultado // SetMailTest, correo_prueba.go

	jobsControl jobs.Control // SetJobsControl, trabajos_fondo.go

	accountList func(context.Context, cuentas.Filtro) ([]cuentas.Cuenta, error) // SetInstanceAccounts, cuentas_csv.go

	dbMetricsOnce sync.Once // métricas que salen de la base (metricas_db.go)
	dbMetrics     *dbMetrics

	global   *http.ServeMux
	projects *http.ServeMux
	origin   string

	ssoKey []byte // deriva la clave de las direcciones de entrada SSO (sso_reserva.go)

	space *espacio.Service // tope de espacio por dueño (espacio.go)

	deps        *deps.Service     // dependencias y avisos de fallos (deps_page.go)
	analysis    *analysis.Service // analisis_page.go
	taskSecrets *tasks.Secrets    // secretos y aceptaciones de las tareas en runners (tareas.go)
	taskRuns    tasks.RunViews    // ejecuciones de tareas; lo pone wireTaskRuns (ejecuciones.go)
	taskState   any               // lo demás que necesiten las ejecuciones
	push        *push.Service     // avisos al teléfono (telefono.go); nil: apagados

	proxyWarned sync.Once // el aviso de un proxy sin declarar sale una vez (ip_cliente.go)

	envio       *auditstream.Service // envío continuo de la auditoría (auditoria_envio.go)
	automations *automations.Service // automatizaciones de issues (automatizaciones.go)
}

// Space es el tope de espacio por dueño; la cola reparte y avisa con él.
func (s *Server) Space() *espacio.Service { return s.space }

// jigdProjects es cuántos proyectos admite jigd a la identidad de jighub en la nube: su `projects_total` por omisión y el
// `projects_per_identity` que escribe deploy/linux.
const jigdProjects = 500

// Conversation es el servicio de conversación; la cola elimina con él lo borrado.
func (s *Server) Conversation() *conv.Service { return s.conv }

// New arma el servidor y registra la organización de esta instalación.
func New(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, jd *jigd.Client) (*Server, error) {
	base := store.New(db.Joined{Pool: pool})
	q := recuerdo.Queries{Queries: base} // la sesión y los permisos, una vez por petición
	a, err := auth.New(pool, q, cfg.BaseURL, cfg.Secure())
	if err != nil {
		return nil, err
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: cfg.OrgSlug, Name: cfg.OrgName, Private: !cfg.OrgPublic})
	if err != nil {
		return nil, err
	}
	switch {
	case len(cfg.TrustedProxies) > 0:
	case cfg.ClientIPHeader != "":
		slog.Warn("JIGHUB_CLIENT_IP_HEADER no tiene efecto sin JIGHUB_TRUSTED_PROXIES: declara la dirección de tu proxy")
	case cfg.Secure(): // con https delante suele haber un proxy
		slog.Warn("JIGHUB_TRUSTED_PROXIES está vacía y la dirección pública es https: si hay un proxy delante, decláralo; " +
			"sin eso todos los que entran por él comparten los frenos por dirección") // idioma: no
	}
	authz.WatchDiskFile(cfg.DiskFullFile)
	if cfg.ProjectCreation == "admin" {
		authz.RestrictCode(q)
	} else {
		authz.RestrictCode(nil)
	}
	az := authz.New(q)
	jd.SetTapado(desdefuera.DeJig(az, base))
	acc := accounts.New(pool, az)
	acc.OpenOrgCreation = cfg.OpenOrgs
	acc.InstallOrg = cfg.OrgSlug
	acc.Purged = purgados.In(cfg.DataDir) // las imágenes de una cuenta borrada tampoco vuelven al restaurar
	if cfg.Mode == config.ModeCloud {     // sin planes no hay topes que multiplicar
		acc.FreeOrgs = cfg.FreeOrgsPerPerson
	}
	acc.Sink = jigdVisibility{jd: jd}
	if jd != nil { // las reglas de organización: con revisión exigida nada entra solo al tronco (internal/jigd/revision.go)
		jd.RequireReview(func(ctx context.Context, project string) (bool, error) {
			return accounts.ReviewRequired(ctx, q, project)
		})
	}
	qs := quota.New(pool, cfg.Mode == config.ModeCloud)
	qs.StorageBaseMB = cfg.OwnerStorageMB
	qs.MergedFreeMB = cfg.MergedFreeMB
	space := espacio.New(pool, jd, qs)
	space.BaseURL = cfg.BaseURL
	space.Total = cfg.StorageTotalMB << 20
	space.ProjectQuota = cfg.ProjectQuotaMB << 20
	space.SmallRoom = quota.SmallChange
	if cfg.Mode == config.ModeCloud {
		space.MaxProjects = jigdProjects
	}
	// Un aviso de «no queda sitio» solo nombra los proyectos que quien lo lee puede ver.
	space.CanRead = func(ctx context.Context, user uuid.UUID, p store.Project) bool {
		u, err := q.GetUser(ctx, user)
		return err == nil && az.Can(rls.WithOrg(ctx, p.OrgID), authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p))
	}
	acc.Quota = qs
	acc.TransferFits, acc.ProjectMoved = space.TransferFits, space.ProjectAdded
	daily := &accounts.DailyLimit{Pool: pool, PerDay: cfg.ProjectsPerDay}
	acc.Daily = daily
	acc.AgentsPerPerson = cfg.AgentsPerPerson
	acc.AgentsPerDay = cfg.AgentsPerDay
	a.Quota = qs
	a.CodesPerDay = cfg.AccessCodesPerDay
	prov, err := billing.NewProvider(cfg.Billing)
	if err != nil {
		return nil, err
	}
	if err := qs.Provision(ctx, q, org.ID); err != nil {
		return nil, err
	}
	tk := tokens.New(pool, az)
	tk.Quota = qs
	if err := secretbox.DeclararAnterior(cfg.SecretKey, cfg.SecretKeyAnterior); err != nil {
		return nil, err
	}
	master, err := secretbox.LoadMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	codigoRegistro := arranque.CodigoRegistro(master)
	// Las imágenes externas de README, notas y comentarios pasan por jighub (la CSP no se abre a la red).
	img := imgproxy.New(master, false)
	img.PerHostPerMinute = cfg.ImagesPerHostPerMinute
	img.SetOrigin(cfg.BaseURL)
	designKey := newDesignKey(master)
	var designKeyOld [][]byte
	for _, old := range secretbox.Claves(master)[1:] {
		designKeyOld = append(designKeyOld, newDesignKey(old))
	}
	md.SetImageProxy(img.URL)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		return nil, err
	}
	exch := tokens.NewExchanger(tk, keys, az, q, cfg.BaseURL, cfg.JigdAudiences)
	exch.RequireDPoP = cfg.RequireDPoP
	// Por IP solo se quedan los canjes que fallan; los buenos se cuentan por cuenta.
	canjes, canjesPorCuenta := newLimiter(60, time.Minute).named(obs.LimiterToken), newLimiter(ritmo.DefaultToken, time.Minute)
	exch.Allow = canjes.oauthAllow
	exch.Granted = granted(canjes, canjesPorCuenta)
	oa := oauthsrv.New(pool, az, cfg.BaseURL)
	grants := newLimiter(60, time.Minute).named(obs.LimiterToken)
	oa.Allow = grants.oauthAllow
	oa.Granted = granted(grants, newLimiter(ritmo.DefaultToken, time.Minute))
	oa.DynamicForced = cfg.OAuthDynamic
	rn := runners.New(pool, az, jd)
	acc.RunnerRevoked = func(ctx context.Context, id uuid.UUID, reason string) { rn.Notify(ctx, id, reason) }
	rn.Probe, rn.Issuer = exch.ProbeRunnerToken, exch.Issuer
	oa.Devices, oa.Runners = exch, rn
	tk.OAuth = oa
	u, _ := url.Parse(cfg.BaseURL)
	s := &Server{
		gate: mantenimiento.NewGate(pool), announcements: aviso.NewBoard(pool, cfg.Mode == config.ModeCloud),
		waitingCounts: esperapormi.NewCache(),
		cfg:           cfg, pool: pool, q: tapado.Lecturas(base), fuera: desdefuera.De(az, base), auth: a, authz: az, accounts: acc, space: space, tokens: tk, keys: keys, exch: exch, oauth: oa, runners: rn, audit: audit.New(q), api: api.New(api.Deps{Q: tapado.Lecturas(base), Authz: az, Tokens: tk, BaseURL: cfg.BaseURL, Version: Version, Accounts: acc, Apps: oa, Sessions: aparatos.New(pool, az), Activity: bitacora.New(pool, az), Runners: rn, DB: pool, SecretKey: master}), jd: jd, cortes: &cortejigd.Cortes{DB: pool}, cache: newCache(512), org: org,
		mentionLimit: newLimiter(mentionPerMinute, time.Minute),
		limit:        newLimiter(30, time.Minute).named(obs.LimiterCeremonias), origin: u.Scheme + "://" + u.Host,
		img: img, codigoRegistro: codigoRegistro, designKey: designKey, designKeyOld: designKeyOld, sites: newSiteHost(cfg.SitesDomain, master), twofactor: twofactor.New(pool, master), codeLimit: newLimiter(10, 5*time.Minute).named(obs.LimiterCodigos),
	}
	if cfg.AnonReportsPerHour > 0 {
		s.anonReports = newLimiter(cfg.AnonReportsPerHour, time.Hour).named(obs.LimiterReportes)
	}
	acc.Sink = jigdVisibility{jd: jd, forget: s.forgetJig}
	acc.OnDoubt = s.notifyDoubt
	exch.Frenos = append(exch.Frenos, parada.Freno(q))        // docs/diseno/PARAR-EL-ENJAMBRE.md
	exch.Frenos = append(exch.Frenos, tokens.FrenoHorario(q)) // docs/diseno/HORARIOS-DE-AGENTES.md
	// En mantenimiento no se entra ningún cambio, tampoco por jig (internal/tokens/solo_lectura.go).
	exch.ReadOnly = func(ctx context.Context) (string, bool) { st := s.gate.State(ctx); return st.Message, st.On }
	exch.Frenos = append(exch.Frenos, tokens.FrenoSoloLectura(exch.ReadOnly))
	// Troncos (internal/tokens/troncos.go): agentes limitados a unos. Una congelación de un solo tronco se suma a esta lista.
	exch.Troncos = append(exch.Troncos, tokens.ReglaAgente(q))
	if jd != nil {
		exch.TrunkScope = jd.LandTrunkScope
		exch.SoloRecibe = jd.ReceiveOnly
		exch.JigTrunks = func(ctx context.Context, project string) ([]string, error) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			res, err := jd.Trunks(jigd.WithTrunk(ctx, ""), project)
			if err != nil {
				return nil, err
			}
			var open []string
			for _, t := range res.Trunks {
				if !t.IsClosed() {
					open = append(open, t.Name)
				}
			}
			return open, nil
		}
		jd.RequireTrunk(exch.TroncoCerrado)
	}
	s.wireFreeze(pool, jd) // docs/diseno/VENTANAS-DE-CONGELACION.md
	s.api.SetEntryGate(exch)
	s.api.SetMaintenance(mantenimiento.Switch{Pool: pool})
	s.api.SetStopping(s.apagado.contexto()) // las esperas de «?wait=» contestan al apagar
	s.api.SetInstanceCaps(instanceCapsBridge{s})
	exch.JigdProjects = s.jigProjects // lo que dijo la última comparación: canjear no llama a jig
	exch.Emitidos = s.cortes          // para cortar solo a quien llevaba un proyecto que se cierre
	s.descargas.maxTotal, s.descargas.maxBytes = cfg.MaxDownloads, cfg.DownloadMaxMB<<20
	// Planes, cuotas y facturación (modo cloud): se enganchan aquí para no tocar la línea de arriba.
	s.quota, s.billing = qs, billing.New(pool, az, prov, qs)
	s.api.SetQuota(qs)
	s.api.SetOrgAgentsLimit(cfg.OrgAgentsPerMinute)
	s.limits = ritmo.NewLive(pool) // límites de peticiones que cambia quien administra (jighub admin limites)
	s.api.SetLimits(s.limits)
	s.api.SetInstanceUsage(func(ctx context.Context, days int) (informeuso.Informe, error) { // jighub admin uso
		return informeuso.Leer(ctx, pool, days, time.Now())
	})
	s.api.SetInstanceMetering(func(ctx context.Context, month time.Time) (informeuso.Medicion, error) { // jighub admin medicion
		return informeuso.Mes(ctx, pool, month, time.Now())
	})
	s.usage = apiusage.NewRecorder(q) // uso por token y aplicación (uso_api.go)
	s.api.SetUsage(s.usage)
	if cfg.Mode == config.ModeCloud {
		s.api.SetOrgLimit(cfg.APIOrgPerMinute)
	}
	var providers []social.Provider
	if cfg.GitHub.Enabled() {
		providers = append(providers, social.NewGitHub(social.GitHubConfig{ClientID: cfg.GitHub.ClientID, ClientSecret: cfg.GitHub.ClientSecret}))
	}
	if cfg.Google.Enabled() {
		providers = append(providers, social.NewGoogle(social.GoogleConfig{ClientID: cfg.Google.ClientID, ClientSecret: cfg.Google.ClientSecret}))
	}
	s.social = social.NewRegistry(providers...)
	if cfg.Push {
		vapid, err := llaves.Cargar(ctx, pool, master, llaves.Avisos, push.Derive)
		if err != nil {
			return nil, err
		}
		if s.push, err = push.New(pool, q, vapid, cfg.BaseURL); err != nil {
			return nil, err
		}
		s.push.Cloud, s.push.Subject = cfg.Mode == config.ModeCloud, s.MailSubject
	}
	s.conv = conv.New(pool, q)
	s.conv.Purged = purgados.In(cfg.DataDir) // lo eliminado para siempre no vuelve al restaurar (purgados.go)
	if cfg.Purge == config.PurgeDelete {
		if err := s.conv.EnablePurge(ctx); err != nil {
			slog.ErrorContext(ctx, "JIGHUB_PURGA=borrar sin la protección de lo que borró la moderación: se queda en contar", "error", err)
		}
	}
	md.SetOrigin(cfg.BaseURL)
	s.conv.Tip = s.lineTipOf // los enlaces a líneas sin @N se fijan al escribirlos (code_lineas.go)
	s.com = community.New(pool, q)
	s.com.Revoked = acc.NotifyRevokedRunners
	s.conv.Meter = s.textLimit()
	s.com.Meter = s.conv.Meter
	s.com.First = s.conv
	s.limitNotices()
	// Los alcances que jig recibe son otra puerta de escritura: un agente de una organización privada no escribe fuera de ella.
	exch.Outside = func(ctx context.Context, actor authz.Actor, org uuid.UUID) bool {
		u, err := q.GetUser(ctx, actor.ID)
		return err != nil || s.com.AgentReach(ctx, u, org) != nil
	}
	s.com.Quota, s.com.Space, s.com.Daily = qs, space, daily
	oa.Space = space
	s.wiki = wiki.New(q, s.conv, az, s.com)
	s.wiki.Room = space
	s.api.SetWiki(api.WikiTools{Wiki: s.wiki})
	s.api.SetPurged(s.conv.Purged)
	s.api.SetConsumption(api.ConsumptionTools{Text: s.textLimit(), Space: s.space}) // cuánto lleva cada cuenta de sus topes
	s.sp = sponsors.New(pool, q)
	s.conv.Register(discussionKind())
	s.labels = labels.New(q, s.conv)
	s.reviews = review.New(q, s.conv)
	if jd != nil {
		s.reviews.Jig, s.reviews.BaseURL = jd, cfg.BaseURL // cada revisión deja en la ficha del @N quién, el resultado y el enlace
	}
	s.wireWebhooks(master)
	s.wireAuditStreams(master)
	s.wireSSO(master)
	s.wireCI()
	s.wirePropuestas()
	s.wireChecks()
	huellas, err := llaves.Cargar(ctx, pool, master, llaves.Huellas, func(m []byte) ([]byte, error) { return claves.Key(m), nil })
	if err != nil {
		return nil, err
	}
	if s.unsubDerived, err = llaves.Cargar(ctx, pool, master, llaves.Baja, func(m []byte) ([]byte, error) { return notify.UnsubscribeKey(m), nil }); err != nil {
		return nil, err
	}
	s.wireClaves(huellas)
	s.wireAgentLimits()
	s.hookReleases()
	s.wirePaquetes()
	s.wireIssues()
	s.wireAutomations() // tras wireIssues
	s.wireBudgets()     // tras wirePropuestas y wireIssues: frena en los dos
	s.deps = &deps.Service{Q: q, Pool: pool, Authz: az}
	s.analysis = &analysis.Service{Q: q, Pool: pool, Room: s.space.Fits, Checks: s.checks, OnAlert: s.bridge.AnalysisAlert, OnRegression: s.bridge.AnalysisRegression} // tras wireChecks y wireWebhooks
	s.taskSecrets = tasks.NewSecrets(pool, q, az, master)
	s.wireTaskRuns()
	if jd != nil { // un *jigd.Client nil dentro de la interfaz no es nil
		s.cortes.JigD = jd
	}
	if jd != nil {
		s.api.SetFixedReads(func(p store.Project) cargar.CrossJD { return s.fijas(p) })
	}
	s.api.SetTools(api.Tools{JigAgent: s.cortes.Puede, JD: jd, UploadMaxMB: cfg.LandMaxMB, UploadMaxFiles: cfg.MaxFiles, Conv: s.conv, Labels: s.labels, Reviews: s.reviews, Webhooks: s.hooks, Deps: s.deps, Analysis: s.analysis, AnalysisPerHour: cfg.AnalysisUploadsPerHour, AuditStreams: s.envio, OnApproval: s.approvalDecided, OnRevert: s.forgetReverted, OnIncidentClaim: s.incidentClaimed, OnVerifyCancel: s.forgetVerify, MentionText: s.MentionText, Space: s.space, OnCommit: s.forgetReverted, OnGraft: s.forgetCarried, IndexSymbols: s.enqueueSymbols, IndexText: s.enqueueMissingText, IndexTextAt: s.enqueueTextAt, SearchDB: pool, TaskRuns: s.TaskRuns(), Sizes: s.space})
	s.api.SetPackages(s.apiPaquetes())
	s.api.SetIssueFiles(s.issueFileTools())
	s.api.SetIssueSources(s.issueSourceTools()) // issues_importar.go
	s.api.SetMigrations(api.MigrationTools{Service: func() *migrate.Service { return s.mig }})
	s.api.SetAccountSteps(s.accountSteps) // bienvenida_api.go
	s.api.SetJigAccess(api.JigAccess{Folders: s.jigFolders(), Remote: cfg.JigdRemoteURL()})
	s.api.SetProjectExports(api.ProjectExportTools{Exports: s.ProjectExports})
	s.api.SetProjectImage(s.projectImageTools()) // permiso_imagen.go
	s.api.SetDesign(designAPI{s})                // diseno_api.go
	s.api.SetArchive(s.archiveTools())           // code_descargas.go
	s.api.SetAvatar(s.avatarTools())             // permiso_foto.go
	s.api.SetAccessReview(s.reviewTools)         // revision_accesos.go
	if cfg.IssueImages {
		s.api.SetIssueImages(s.issueImageTools())
	} else {
		s.api.SetNoIssueImages()
	}
	if s.sites != nil {
		s.api.SetSites(api.SiteTools{URL: s.siteURL, Withdrawn: s.siteWithdrawn, FolderCheck: s.siteFolderCheck, Serving: s.siteServing})
	} else {
		s.api.SetNoSites()
	}
	if cfg.Traffic {
		s.traffic = trafico.New()
	}
	s.routes()
	return s, nil
}

// Handler devuelve el manejador raíz con sus capas de seguridad y registro.
func (s *Server) Handler() http.Handler {
	return obs.WithRequestIDMiddleware(s.clientAddr(s.logging(earlyData(recordar(s.precarga(s.sitesFirst(vivo(compress(htmxOnlyPages(keepTyped(s.security(averia.Wrap(s.recoverer(serveJH(jhDir(), s.cfg.BaseURL, s.dbGuard(s.gate.Wrap(s.withSession(s.guard(s.badTextGate(s.juntarEntrada(s.plainNotice(s.privateDoor(s.ssoScoped(s.scope(s.withActor(s.sameOrigin(s.diskGate(s.uploadGate(s.withPhotos(s.withClosing(vuelveAInicio(http.HandlerFunc(s.dispatch)))))))))))))))))))))))))))))))))
}

// recordar hace que cada lectura pregunte una sola vez por su sesión y sus permisos (db.Once). Lo que escribe no recuerda:
// vuelve a mirarlos después de recibir lo que manda quien pide (una subida tarda, y entre tanto se le puede quitar el acceso).
func recordar(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			r = r.WithContext(db.Remember(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}

// reserved son los primeros segmentos de ruta que no son una organización.
var reserved = map[string]bool{
	"hoy":       true, // el resumen del día (hoy.go)
	"preguntas": true, // sin página propia: lo que esperan los agentes está en Inicio; el nombre sigue reservado
	"insignias": true,
	"":          true, "static": true, "assets": true, "entrar": true, "registro": true, "recuperar": true, "salir": true,
	"salud": true, "precarga": true, "listo": true, "metrics": true, "proyectos": true, "para-mirar": true, "avisos": true, "ajustes": true, "api": true, "favicon.ico": true, "robots.txt": true, "sitemap.xml": true, "temas.atom": true, "sitemap": true, "tarjeta.png": true,
	"orgs": true, "oauth": true, "dispositivo": true, "idioma": true, ".well-known": true, "invitacion": true, "mcp": true,
	"avatar": true, "temas": true, "scim": true, "nuevo": true, "importar": true, "importaciones": true, "colecciones": true, "para-empezar": true, "enviado": true, "agentes": true, "buscar": true, "u": true, "moderacion": true, "admin": true, "issues": true, "propuestas": true, "por-revisar": true,
	"migrar": true, "migraciones": true, "traer": true, "img": true, "enlace": true, "sso": true, "hooks": true, "paleta": true,
	"jh": true, "descargas": true, // jh.go
	"v1":       true,             // con jigd abierto, el proxy manda /v1/ a jigd
	"registry": true, "v2": true, // registros de paquetes (paquetes_registro.go); /v2/ es donde docker lo busca
	"push": true, "pwa": true, "sw.js": true, "manifest.webmanifest": true, // el teléfono (telefono.go)
}

// muxFor es el mux que atiende una petición: una ruta registrada en otro no la recibe nunca.
func (s *Server) muxFor(r *http.Request) *http.ServeMux {
	seg := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)[0]
	if reserved[seg] {
		return s.global
	}
	return s.projects
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	if s.followRenamed(w, r) { // direcciones de una organización o una cuenta que cambió de nombre (renombrar.go)
		return
	}
	if to, ok := s.formPage(r); ok { // recargar una página pintada por un formulario (recargar.go)
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	if s.unroutedSubmit(w, r) { // errores_salidas.go
		return
	}
	switch s.muxFor(r) {
	case s.global:
		if s.unknownPage(r) { // una dirección mal escrita en un navegador no acaba en el «404 page not found» de Go
			s.notFound(w, r)
			return
		}
		s.braked(s.global, w, r)
	default:
		s.braked(s.projects, w, r)
	}
}

// unknownPage dice si es un navegador pidiendo una página que no existe; la API y los clientes reciben la respuesta corta.
func (s *Server) unknownPage(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	if _, pattern := s.global.Handler(r); pattern != "" {
		return false
	}
	asPost := r.Clone(r.Context()) // una ruta que solo admite POST no es desconocida (recargar.go)
	asPost.Method = http.MethodPost
	_, pattern := s.global.Handler(asPost)
	return pattern == ""
}

func (s *Server) routes() {
	g := http.NewServeMux()
	g.Handle("GET /static/", http.StripPrefix("/static/", s.staticHandler()))
	g.HandleFunc("GET "+diagramFramePath, s.diagramFrame) // marco.go
	g.HandleFunc("GET /{$}", s.home)
	g.HandleFunc("POST /{$}", s.needUser(s.inicioSeen))
	g.HandleFunc("GET /salud", s.health)
	g.Handle("GET "+imgproxy.Path, s.img)
	g.HandleFunc("GET /listo", s.ready)
	g.HandleFunc("GET /metrics", s.metrics)
	g.HandleFunc("GET /entrar", s.loginForm)
	g.HandleFunc("POST /entrar/inicio", s.loginBegin)
	g.HandleFunc("POST /entrar/fin", s.loginFinish)
	g.HandleFunc("GET /registro", s.setupForm)
	g.HandleFunc("POST /registro/inicio", s.setupBegin)
	g.HandleFunc("POST /registro/fin", s.setupFinish)
	g.HandleFunc("GET "+recoverPath, s.recover)
	g.HandleFunc("POST "+recoverPath, s.recoverLink)
	g.HandleFunc("POST /salir", s.logout)
	g.HandleFunc("POST /idioma", s.elegirIdioma) // idioma.go
	g.HandleFunc("POST /precarga/usada", s.precargaUsada)
	g.Handle("/api/", s.oauth.WithResourceMetadata(s.liveAPI(s.api)))
	g.HandleFunc("GET /api/{$}", s.apiDocs)
	g.Handle("/mcp", s.usage.Count(apiusage.RouteMCP, s.mcpHandler()))
	g.Handle("POST /oauth/token", s.usage.Count(apiusage.RouteExchange, s.oauth.TokenRoute(http.HandlerFunc(s.exch.HandleToken))))
	g.HandleFunc("GET /.well-known/jwks.json", s.exch.HandleJWKS)
	g.Handle("GET /.well-known/oauth-authorization-server", s.oauth.MergeMetadata(http.HandlerFunc(s.exch.HandleMetadata)))
	s.registerSeguridad(g)
	g.HandleFunc("GET /proyectos", s.needUser(s.resumeReturn(s.projectList)))
	g.HandleFunc("GET /proyectos/conmutador", s.projectSwitcher)
	g.HandleFunc("GET /proyectos/sin-acceso", s.accessLost)
	g.HandleFunc("GET /avisos/contadores", s.needUser(s.inboxCounter))
	g.HandleFunc("GET /issues", s.issuesGlobal)
	g.HandleFunc("POST /issues/vistas", s.needUser(s.issueViewSave)) // vistas_globales.go
	g.HandleFunc("POST /issues/vistas/{id}/borrar", s.needUser(s.issueViewRemove))
	g.HandleFunc("GET /propuestas", s.needUser(s.propGlobal))
	g.HandleFunc("POST /por-revisar/posponer", s.needUser(s.postponeWaiting)) // espera_posponer.go
	g.HandleFunc("POST /por-revisar/despertar", s.needUser(s.wakeWaiting))
	g.HandleFunc("GET /paleta", s.paletteJSON)
	s.routesVivoGlobal(g)
	s.routesWebhooksOrg(g)
	s.routesIssueTypes(g)
	g.HandleFunc("GET "+mySubsPath, s.needUser(s.mySubsPage)) // suscripciones.go
	g.HandleFunc("POST "+mySubsPath, s.needUser(s.mySubsDo))
	g.HandleFunc("GET "+myWatchesPath, s.needUser(s.myWatchesPage)) // suscripciones_proyectos.go
	g.HandleFunc("POST "+myWatchesPath, s.needUser(s.myWatchesDo))
	g.HandleFunc("GET "+savedLaterPath, s.needUser(s.savedLaterPage)) // para_despues.go
	s.global = g

	p := http.NewServeMux()
	p.HandleFunc("POST /{org}/{proj}/por-revisar/quitarme", s.project(s.writer(authz.ProjectComment, s.porRevisarQuitarme)))
	p.HandleFunc("GET /{org}/{proj}/{$}", s.project(s.homePage))
	p.HandleFunc("GET /{org}/{proj}/docs/{path...}", s.project(s.docPage)) // portada_docs.go
	p.HandleFunc("GET /{org}/{proj}/arbol/{path...}", s.project(s.codeDir))
	p.HandleFunc("GET /{org}/{proj}/archivo/{path...}", s.visitorTurn(s.project(s.codeFile)))
	p.HandleFunc("GET /{org}/{proj}/lineas/{path...}", s.project(s.codeLineQuote))
	p.HandleFunc("GET /{org}/{proj}/hablan/{path...}", s.visitorTurn(s.project(s.codeTalks)))  // code_hablan.go
	p.HandleFunc("GET /{org}/{proj}/porque/{path...}", s.visitorTurn(s.project(s.codePorque))) // porque.go
	p.HandleFunc("GET /{org}/{proj}/arbol-lateral/{path...}", s.project(s.arbolLateral))
	p.HandleFunc("GET /{org}/{proj}/crudo/{path...}", s.project(s.codeRaw))
	p.HandleFunc("GET /{org}/{proj}/descargar/{file}", s.projectBearer(s.codeDownload)) // aparta su memoria dentro, tras tomar puesto
	p.HandleFunc("GET /{org}/{proj}/historia-lineas/{path...}", s.visitorTurn(s.heavy(fixed(lineHistoryMemory), s.project(s.codeLineHistory))))
	p.HandleFunc("GET /{org}/{proj}/quien-puso/{path...}", s.visitorTurn(s.heavy(fixed(textHistoryMemory), s.project(s.codeTextHistory))))
	p.HandleFunc("GET /{org}/{proj}/quien-puso", s.visitorTurn(s.heavy(fixed(textHistoryMemory), s.project(s.codeTextHistory))))
	p.HandleFunc("GET /{org}/{proj}/historia/{path...}", s.visitorTurn(s.project(s.codeHistory)))
	p.HandleFunc("GET /{org}/{proj}/historia", s.visitorTurn(s.project(s.codeHistory)))
	p.HandleFunc("GET /{org}/{proj}/borrados", s.visitorTurn(s.project(s.codeDeleted)))            // code_borrados.go
	p.HandleFunc("GET /{org}/{proj}/debajo", s.visitorTurn(s.project(s.codeUnder)))                // debajo.go
	p.HandleFunc("GET /{org}/{proj}/borrados/{path...}", s.visitorTurn(s.project(s.codeDeleted)))  // code_borrados.go
	p.HandleFunc("GET /{org}/{proj}/peso", s.visitorTurn(s.project(s.codeWeight)))                 // code_peso.go
	p.HandleFunc("GET /{org}/{proj}/peso/{path...}", s.visitorTurn(s.project(s.codeWeight)))       // code_peso.go
	p.HandleFunc("GET /{org}/{proj}/mas-cambiados", s.visitorTurn(s.project(s.codeHot)))           // code_cambiados.go
	p.HandleFunc("GET /{org}/{proj}/mas-cambiados/{path...}", s.visitorTurn(s.project(s.codeHot))) // code_cambiados.go
	p.HandleFunc("GET /{org}/{proj}/comparar/{range}", s.visitorTurn(s.heavy(fixed(compareMemory), s.project(s.codeCompare))))
	p.HandleFunc("GET /{org}/{proj}/comparar", s.project(s.compareGo))
	// Comparar con otro proyecto (comparar_proyectos.go).
	p.HandleFunc("GET /{org}/{proj}/comparar-con", s.heavy(fixed(compareMemory), s.project(s.compareProjects)))
	p.HandleFunc("GET /{org}/{proj}/comparar-con/diff.json", s.heavy(compareWeight, s.project(s.compareProjectsJSON)))
	p.HandleFunc("GET /{org}/{proj}/comparar-con/resumen.json", s.heavy(fixed(reviewSummaryMemory), s.project(s.compareProjectsSummaryJSON))) // resumen_revision.go
	p.HandleFunc("GET /{org}/{proj}/diff-rango/{range}", s.visitorTurn(s.heavy(compareWeight, s.project(s.codeCompareJSON))))
	p.HandleFunc("GET /{org}/{proj}/ir", s.project(s.goRef))
	p.HandleFunc("GET /{org}/{proj}/buscar", s.searchGate(s.project(s.searchPage)))
	p.HandleFunc("GET /{org}/{proj}/por-hacer", s.scanGate(s.project(s.codeMarks))) // code_porhacer.go
	p.HandleFunc("GET /{org}/{proj}/contadores", s.project(s.projectCounters))
	p.HandleFunc("GET /{org}/{proj}/acerca/lenguajes", s.project(s.acercaLenguajes))
	p.HandleFunc("GET /{org}/{proj}/tronco", s.project(s.trunk))
	p.HandleFunc("GET /{org}/{proj}/tronco.atom", s.projectBearer(s.trunkAtom))
	p.HandleFunc("GET /{org}/{proj}/para-empezar.atom", s.project(s.startersAtom))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}", s.visitorTurn(s.project(s.changeSummary)))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/archivos", s.visitorTurn(s.project(s.changeFiles)))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/diff.json", s.visitorTurn(s.project(s.changeDiffJSON)))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/resumen.json", s.visitorTurn(s.project(s.changeReviewSummaryJSON))) // resumen_revision.go
	p.HandleFunc("GET /{org}/{proj}/diff-rango/{range}/resumen.json", s.visitorTurn(s.project(s.rangeReviewSummaryJSON)))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/motivo.json", s.project(s.changeLineMotive))
	p.HandleFunc("GET /{org}/{proj}/diff-rango/{range}/motivo.json", s.project(s.compareLineMotive))
	p.HandleFunc("GET /{org}/{proj}/estado", s.project(s.statusFragment))
	p.HandleFunc("GET /{org}/{proj}/acceso", s.projectAccess)
	s.routesVivoProject(p)
	s.routesIssues(p)
	s.routesIssueImages(p)
	s.routesWebhooksProject(p)
	// Conversación, etiquetas y revisión (conversation.go, labels_page.go).
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/revision", s.project(s.changeReview))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/pruebas", s.project(s.changeTests))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/comentarios.json", s.project(s.changeComments))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/vivo", s.project(s.changeLive))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/vistos.json", s.project(s.changeViewed))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/mios.json", s.project(s.changeMineJSON))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/visto", s.project(s.writer(authz.ProjectComment, s.postViewed)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/comentarios", s.project(s.writer(authz.ProjectComment, s.postComment)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/descripcion", s.project(s.writer(authz.ProjectLand, s.postDescription)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/reaccion", s.project(s.writer(authz.ProjectComment, s.reactLand)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/etiquetas", s.project(s.writer(authz.ProjectLand, s.postLabel)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/revision", s.project(s.writer(authz.ProjectLand, s.postReview)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/revision/lote/enviar", s.project(s.writer(authz.ProjectComment, s.submitBatch)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/revision/lote/descartar", s.project(s.writer(authz.ProjectComment, s.discardBatch)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/enlaces", s.project(s.writer(authz.ProjectLand, s.postLink)))
	p.HandleFunc("POST /{org}/{proj}/revision/{id}/resolver", s.project(s.writer(authz.ProjectLand, s.resolveReview)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/solicitudes", s.project(s.writer(authz.ProjectLand, s.postReviewRequest)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/solicitudes/{id}/retirar", s.project(s.writer(authz.ProjectLand, s.withdrawReviewRequest)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/editar", s.project(s.writer(authz.ProjectComment, s.editComment)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/borrar", s.project(s.writer(authz.ProjectComment, s.deleteComment)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/reaccion", s.project(s.writer(authz.ProjectComment, s.reactComment)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/resolver", s.project(s.writer(authz.ProjectComment, s.resolveThread)))
	p.HandleFunc("POST /{org}/{proj}/comentarios/{id}/tarea", s.project(s.writer(authz.ProjectComment, s.toggleTask)))
	p.HandleFunc("GET /{org}/{proj}/comentarios/{id}/historial", s.project(s.commentHistory))
	p.HandleFunc("GET /{org}/{proj}/comentarios/{id}/cita", s.project(s.commentCite))
	p.HandleFunc("POST /{org}/{proj}/vista-previa", s.project(s.previewer(s.mdPreview)))
	p.HandleFunc("GET /{org}/{proj}/autocompletar", s.project(s.autocomplete))
	p.HandleFunc("GET /{org}/{proj}/etiquetas", s.project(s.labelsPage))
	p.HandleFunc("POST /{org}/{proj}/etiquetas", s.project(s.labelWriter(s.labelCreate)))
	p.HandleFunc("POST /{org}/{proj}/etiquetas/{id}/editar", s.project(s.labelWriter(s.labelEdit)))
	p.HandleFunc("POST /{org}/{proj}/etiquetas/{id}/borrar", s.project(s.labelWriter(s.labelDelete)))
	p.HandleFunc("POST /{org}/{proj}/etiquetas/de-la-organizacion", s.project(s.writer(authz.ProjectSettings, s.labelAddDefaults)))
	p.HandleFunc("GET /{org}/{proj}/etiquetas/{id}/fusionar", s.project(s.labelMergePage))
	p.HandleFunc("POST /{org}/{proj}/etiquetas/{id}/fusionar", s.project(s.writer(authz.ProjectSettings, s.labelMerge)))
	s.routesSimbolos(p)
	s.routesDeps(p)
	s.registerEdicion(p)
	s.registerBorrado(p)
	s.registerGestion(p)
	s.registerSubida(p)
	s.registerRevertir(p)
	s.registerFormatoMarcar(p)
	s.registerLlevar(p)
	s.registerReplace(p) // code_reemplazar.go
	p.HandleFunc("GET /{org}/{proj}/{rest...}", s.notFound)
	s.registerPropuestas(p)
	s.registerCuentas(g, p)
	s.registerComunidad(g, p)
	s.registerSEO(g, p) // robots, sitemap, tarjetas sociales e insignia (seo.go, tarjeta.go)
	s.registerProyectosNuevos(g, p)
	s.registerPaquetes(g, p)
	s.registerEnvio(p)
	s.registerPortadas(p)
	s.registerSummaries(p) // resumenes.go
	s.registerPins(p)      // fijados.go
	s.registerReminders(p) // recordatorios.go
	s.registerWiki(p)
	s.registerMigrar(g)
	s.registerTareas(p)
	s.routesTaskRuns(g, p)
	s.projects = p
}

// --- capas ---

// contentPolicy es la política de contenido de una página; formAction dice adónde pueden enviarse sus formularios.
func contentPolicy(nonce, formAction string) string {
	return "default-src 'self'; script-src 'self' 'nonce-" + nonce + "'; style-src 'self'; img-src 'self' data:; " +
		"font-src 'self'; connect-src 'self'; frame-src 'self'; object-src 'none'; base-uri 'none'; form-action " + formAction + "; frame-ancestors 'none'"
}

func (s *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := newNonce()
		h := w.Header()
		h.Set("Content-Security-Policy", contentPolicy(nonce, "'self'"))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), publickey-credentials-get=(self), publickey-credentials-create=(self)")
		if s.cfg.Secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		setIsolationHeaders(h, r.URL.Path)
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(writeBudget)) // lo quita quien transmite (guardWriter)
		w = &guardWriter{ResponseWriter: w, path: r.URL.Path}
		ctx := templ.WithNonce(context.WithValue(r.Context(), vbase.KeyNonce, nonce), nonce)
		ctx = withJigAccess(ctx, s.jigAccess())
		ctx = withSites(ctx, s.sites != nil)
		if s.cfg.DiffColor {
			ctx = ui.ConColorDeDiff(ctx)
		}
		ctx = withSelfService(ctx, s.selfServiceHelp())
		ctx = context.WithValue(ctx, vbase.KeyCerrado, s.pideCuenta)
		ctx = idiomaDePeticion(ctx, h, r)
		if c, err := r.Cookie("jighub_tema"); err == nil && (c.Value == "claro" || c.Value == "oscuro") {
			ctx = context.WithValue(ctx, vbase.KeyTema, c.Value)
			ctx = ui.ConTema(ctx, c.Value)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withActor deja en el contexto quién hace la petición: lo pregunta el emisor de tokens hacia jigd cuando algo escribe. Solo las
// pantallas se identifican con la cookie; la API, el MCP y los endpoints de máquina ponen ellos su actor (o ninguno).
func (s *Server) withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		cookie := !strings.HasPrefix(p, "/api/") && p != "/mcp" && !strings.HasPrefix(p, "/scim/") && !oauthMachinePath(p) && !registryPath(p)
		seen := r.WithContext(context.WithoutCancel(r.Context()))
		next.ServeHTTP(w, r.WithContext(authz.WithActor(tapado.ConFuera(tope.WithOrigin(r.Context(), clientIP(r)), s.fuera), func() authz.Actor {
			if cookie {
				if u, ok := s.currentUser(seen); ok {
					return actorOf(&u)
				}
			}
			return authz.Anonymous()
		})))
	})
}

// oauthMachinePath son los endpoints OAuth que llama una aplicación con su propio secreto o sin sesión (nunca con la cookie): /oauth/authorize no, que es una página con cookie.
func oauthMachinePath(p string) bool {
	return p == "/oauth/token" || p == "/oauth/revoke" || p == "/oauth/introspect" || p == "/oauth/register" || p == "/oauth/device_authorization"
}

// sameOrigin rechaza escrituras que no vengan de esta misma página (defensa contra CSRF además de SameSite=Lax).
func (s *Server) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			// La API, SCIM y el endpoint de tokens se autentican con un secreto en la petición (nunca con cookies): no hay CSRF que frenar.
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/mcp" || strings.HasPrefix(r.URL.Path, "/scim/") || oauthMachinePath(r.URL.Path) {
				break
			}
			// Los registros de paquetes solo miran el token; la cookie ahí no vale.
			if registryPath(r.URL.Path) {
				break
			}
			// El buzón de las tareas lo llama la máquina que las ejecuta, sin cookie: la autentican su token y la prueba DPoP.
			if strings.HasPrefix(r.URL.Path, tasks.OutboxPrefix) {
				break
			}
			// La baja del correo se aplica sin sesión ni cookie (un clic desde el cliente de correo): la autoriza el token firmado.
			if r.URL.Path == notify.UnsubscribePath || r.URL.Path == vbase.StatusUnsubPath {
				break
			}
			// El ACS de SAML recibe el POST del proveedor de identidad, de otro origen por definición: samlACS no procesa una petición de
			// otro sitio (la reenvía desde jighub) y lo que autentica es la firma y la ceremonia, no el Origin (sso_saml.go).
			if isSAMLACS(r.URL.Path) {
				break
			}
			o := r.Header.Get("Origin")
			if o == "" {
				if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "same-origin" && sfs != "none" {
					refuseOrigin(w, r)
					return
				}
			} else if o != s.origin {
				refuseOrigin(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code   int
	stream bool // flujo SSE o espera de eventos: su duración no es la de una petición lenta
}

func (w *statusWriter) markStream() {
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") || w.Header().Get(api.WaitedHeader) != "" {
		w.stream = true
	}
}

func (w *statusWriter) WriteHeader(c int) {
	w.code = c
	w.markStream()
	w.ResponseWriter.WriteHeader(c)
}

// Unwrap deja que http.ResponseController llegue a la conexión (plazos de lectura y escritura).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *statusWriter) Flush() {
	w.markStream()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		ctx, tm := jigd.WithTiming(r.Context())
		obs.Default.InFlight(1)
		defer func() { // diferido: una descarga cortada sale con pánico (http.ErrAbortHandler) y también se anota
			obs.Default.InFlight(-1)
			if sw.stream {
				obs.Default.ObserveStream(r.Method, sw.code)
			} else {
				obs.Default.Observe(r.Method, sw.code, time.Since(start))
			}
			if !strings.HasPrefix(r.URL.Path, "/static/") {
				n, d := tm.Calls()
				slog.InfoContext(r.Context(), "http", "método", obs.Method(r.Method), "ruta", r.URL.Path, "código", sw.code, "ms", time.Since(start).Milliseconds(), "jigd_n", n, "jigd_ms", d.Milliseconds())
			}
		}()
		next.ServeHTTP(sw, r.WithContext(ctx))
	})
}

// recoverer va por dentro de security (la página de error necesita el nonce y el tema) y de logging (el 500 queda anotado).
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { // cortar la conexión a propósito (una descarga a medias): no es un fallo nuestro
					panic(v)
				}
				slog.ErrorContext(r.Context(), "pánico en una ruta", "ruta", r.URL.Path, "error", v, "pila", string(debug.Stack()))
				s.fail(w, r, http.StatusInternalServerError, textos.ProyectoVariosAlgoSeRompio.T(r.Context()), textos.ProyectoVariosPanicoRuta.T(r.Context()))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func newNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawStdEncoding.EncodeToString(b)
}

// limiter limita intentos por IP en una ventana fija (suficiente para frenar fuerza bruta contra las ceremonias).
type limiter struct {
	name   string // valor de la etiqueta de jighub_rate_limited_total; vacío = no cuenta
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

// named fija el nombre con que el limitador cuenta sus rechazos (obs.Limiter…) y devuelve el mismo limitador.
func (l *limiter) named(name string) *limiter {
	l.name = name
	return l
}

func (l *limiter) allow(key string) bool {
	key = tope.OriginKey(key) // las claves que no son direcciones quedan igual
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < l.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		if l.name != "" {
			obs.CountRateLimited(l.name)
		}
		return false
	}
	l.hits[key] = append(kept, now)
	if len(l.hits) > 10000 {
		l.hits = map[string][]time.Time{}
	}
	return true
}

// refund devuelve el último cupo gastado de una clave, cuando lo que se iba a limitar no llegó a ocurrir.
func (l *limiter) refund(key string) {
	key = tope.OriginKey(key)
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.hits[key]); n > 0 {
		l.hits[key] = l.hits[key][:n-1]
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// --- usuario y permisos ---

func (s *Server) currentUser(r *http.Request) (store.User, bool) {
	c, err := r.Cookie(auth.CookieName)
	if err != nil {
		return store.User{}, false
	}
	u, err := s.auth.UserFor(r.Context(), c.Value)
	if err != nil {
		tope.Refused(r.Context(), tope.ByCookie)
		return store.User{}, false
	}
	tope.Proven(r.Context(), tope.ByCookie, u.ID.String())
	idioma.DeLaCuenta(r.Context(), u.Language)
	if !esPrecarga(r) {
		s.auth.Touch(r.Context(), c.Value, clientIP(r)) // «activa hace…» de Ajustes → Sesiones; escribe como mucho una vez por minuto
	}
	return u, true
}

// needUser no se expande en línea: así todas las rutas que envuelve comparten código y pideCuenta las reconoce.
//
//go:noinline
func (s *Server) needUser(h func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.currentUser(r)
		if !ok {
			// En una ruta de una organización que no se ve, sin sesión se responde como si no existiera: nada de mandar a entrar,
			// que la distinguiría de una inventada.
			if slug := r.PathValue("org"); slug != "" {
				if _, _, err := s.com.OrgTarget(r.Context(), authz.Anonymous(), slug, community.TieNone); err != nil {
					s.targetFail(w, r, err)
					return
				}
				// La dirección que copia un miembro de su organización: sin cuenta se ve su página pública, no un muro.
				if r.Method == http.MethodGet && (r.URL.Path == "/orgs/"+slug || r.URL.Path == "/orgs/"+slug+"/proyectos") {
					http.Redirect(w, r, "/"+vbase.Escape(slug), http.StatusSeeOther)
					return
				}
			}
			s.toLogin(w, r)
			return
		}
		h(w, r, u)
	}
}

// pideCuenta dice si abrir href sin sesión manda a entrar. Sale de la misma decisión que protege la ruta: es de needUser (acct y
// adminOnly pasan por él). Lo que la pide dentro de su manejador lo decide cada plantilla con quién mira.
func (s *Server) pideCuenta(href string) bool {
	r, err := http.NewRequest(http.MethodGet, href, nil)
	if err != nil {
		return false
	}
	h, _ := s.muxFor(r).Handler(r)
	f, ok := h.(http.HandlerFunc)
	return ok && reflect.ValueOf(f).Pointer() == reflect.ValueOf(s.needUser(nil)).Pointer()
}

func (s *Server) toLogin(w http.ResponseWriter, r *http.Request) {
	if htmxWrite(r) { // redirigir cambiaría la página por «Entrar» y se llevaría lo escrito (envio.go)
		setNotice(w, r, sessionNotice)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if open, _ := s.auth.SetupOpen(r.Context()); open {
		http.Redirect(w, r, "/registro", http.StatusSeeOther)
		return
	}
	s.rememberProtected(w, r)
	s.sessionEnded(w, r)
	s.ssoOutsideNotice(w, r) // va después: su aviso manda sobre el de la sesión
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
}

// project resuelve {org}/{proj}, comprueba que se pueda ver y entrega el proyecto con el usuario (si lo hay).
func (s *Server) project(h func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
		if err != nil {
			s.notFound(w, r)
			return
		}
		u, logged := s.currentUser(r)
		var up *store.User
		if logged {
			up = &u
		}
		s.juntarProyecto(r, org, up) // lo de las dos comprobaciones que siguen, en una ida (entrada.go)
		// Política «exigir 2FA o passkey» de la organización (dospasos.go). Va antes de buscar el proyecto: a un miembro frenado
		// le responde igual exista o no.
		if s.strongAuthWall(w, r, org, actorOf(up)) {
			return
		}
		p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { // un fallo de la base no es «esa página no existe»
			slog.Error("no se pudo leer el proyecto", "ruta", r.URL.Path, "error", err)
			s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoVariosNoAbrirProyecto.T(r.Context()), textos.ProyectoVariosFalloBaseRecarga.T(r.Context()))
			return
		}
		if errors.Is(err, pgx.ErrNoRows) && s.movedProject(w, r, org, actorOf(up)) {
			return // se traspasó: la dirección vieja lleva a la nueva a quien puede verlo
		}
		if err != nil || !s.canView(r.Context(), p, up) {
			s.notFound(w, r) // lo privado responde como lo que no existe, con sesión y sin ella
			return
		}
		// Escrito con otras mayúsculas: a la forma guardada. Solo al leer y solo a quien ya puede ver el proyecto.
		if to, ok := writtenPath(r, vbase.ProjectRef{Org: org, Project: p}); ok {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		// Sección apagada: ni se lee ni se escribe. Va después de canView, así quien no ve el proyecto recibe lo de siempre.
		if sec, off := secciones.FirstOff(p, secciones.Web(r.Pattern)); off {
			s.sectionOff(w, r, sec)
			return
		}
		// En solo lectura se ve todo y se frena lo que escribe.
		if sec, locked := secciones.Locked(p, secciones.Web(r.Pattern), r.Method, r.Pattern); locked {
			s.fail(w, r, http.StatusForbidden, textos.ProyectoVariosSoloLectura.T(r.Context()), sec.ReadOnlyTextIn(r.Context()))
			return
		}
		if p.JigdDoubtMs != nil && r.URL.Path != "/"+r.PathValue("org")+"/"+r.PathValue("proj")+"/enlace" { // en duda (solo llegan sus dueños): primero se decide
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, vbase.ProjectRef{Org: org, Project: p}.Base()+"/enlace", http.StatusSeeOther)
				return
			}
			s.fail(w, r, http.StatusConflict, textos.ProyectoVariosDecidirProyecto.T(r.Context()), textos.ProyectoVariosRecreadoEnJig.T(r.Context()))
			return
		}
		if p.JigdDoubtMs != nil {
			h(w, r, vbase.ProjectRef{Org: org, Project: p}, up)
			return
		}
		if p.ArchivedAt.Valid && archivedRefuses(r) {
			s.fail(w, r, http.StatusForbidden, textos.ProyectoVariosArchivado.T(r.Context()), textos.ProyectoVariosArchivadoExplica.T(r.Context()))
			return
		}
		if p.JigdUnlinkedName == nil && s.jd.ReceiveOnly(r.Context(), p.JigdProject) { // enlazado por jig push (solo_recibe.go)
			r = r.WithContext(vbase.WithReceiveOnly(r.Context()))
			if s.refuseReceiveOnly(w, r) {
				return
			}
		}
		r = s.withProjectModBadge(r, p, up)                         // contador de reportes y apelaciones en el menú de quien modera (moderacion_sanciones.go)
		r = s.withNav(r, p)                                         // cifras de las pestañas (navegacion.go)
		r = s.withFreeze(r, vbase.ProjectRef{Org: org, Project: p}) // aviso de congelación (congelacion.go)
		r = s.withScheduledDeletion(r, p)                           // «se borrará el…» en la cabecera (borrado_programado.go)
		r = s.withReadable(r, up)                                   // qué otros proyectos lee quien mira, para enlazar `otro#12` solo si puede (issues_entre_proyectos.go)
		ref := vbase.ProjectRef{Org: org, Project: p}
		r = s.withProjectNotice(r, ref) // anuncio_proyecto.go
		// Al leer: a quien está bloqueado no se le ofrecen formularios que luego se le rechazan. Al escribir decide mayWrite.
		if up != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if blocked, _ := s.com.BlockedInProject(r.Context(), p.ID, *up); blocked {
				r = r.WithContext(vbase.WithBlocked(r.Context(), p.ID))
			}
		}
		if p.Visibility != authz.VisPublic {
			w = &sinGuardar{ResponseWriter: w}
		}
		if up == nil && p.Visibility == authz.VisPublic && r.URL.RawQuery != "" && canonicalLists[r.Pattern] { // seo.go
			s.linkCanonical(w, listCanonical(r.URL.EscapedPath(), r.URL.Query()))
		}
		w, counted := s.countVisit(w, r, ref, up)
		h(w, r.WithContext(context.WithValue(r.Context(), claveProyecto{}, ref)), ref, up) // de qué carriles se habla (responsables.go)
		counted()                                                                          // la visita, si se sirvió la página (trafico.go)
	}
}

// writtenPath es la dirección de la petición con el nombre del proyecto como está guardado, si es un GET que lo escribe de otra
// manera. No es permanente: el dueño puede cambiar las mayúsculas y un 301 guardado haría un bucle.
func writtenPath(r *http.Request, ref vbase.ProjectRef) (string, bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || r.PathValue("proj") == ref.Project.Slug {
		return "", false
	}
	seg := strings.SplitN(r.URL.EscapedPath(), "/", 4) // "", organización, proyecto, resto
	if len(seg) < 3 {
		return "", false
	}
	to := ref.Base()
	if len(seg) == 4 {
		to += "/" + seg[3]
	}
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	return to, true
}

// forgetJig olvida todo lo leído de jig que este proceso guarda.
func (s *Server) forgetJig() {
	s.cache.drop("")
	s.jd.Forget()
}

// actorOf es el actor de una cuenta (o el anónimo si no hay). Todas las rutas deciden con s.authz.Can sobre este actor.
func actorOf(u *store.User) authz.Actor {
	if u == nil {
		return authz.Anonymous()
	}
	return authz.ActorOf(*u)
}

func (s *Server) canView(ctx context.Context, p store.Project, u *store.User) bool {
	return s.authz.Can(ctx, actorOf(u), authz.ProjectRead, authz.ProjectRes(p))
}

// --- proyectos de jigd ---

// syncProjects registra como proyectos de jighub los que jigd conoce (modo single con JIGHUB_SYNC_ALL_PROJECTS).
func (s *Server) syncProjects(ctx context.Context) error {
	if !s.cfg.SyncAll {
		return nil
	}
	_, err := memo(s.cache, "sync-projects", 30*time.Second, func() (struct{}, error) {
		list, err := s.jd.ProjectList(ctx)
		if err != nil {
			return struct{}{}, err
		}
		skip := map[string]bool{}
		// Lo que se está creando, derivando o importando lo registra quien lo pidió, en su organización. Se lee antes que los
		// proyectos: el alta suelta la reserva o cierra la importación en la transacción que inserta la fila, así que lo que ya no
		// salga aquí está abajo. En el orden contrario, un alta entre las dos lecturas no saldría en ninguna.
		all := rls.Maintenance(ctx, "sincronizar con jigd: no duplicar lo de ninguna organización, hecho o a medias") // idioma: no
		reserved, err := s.q.ListReservedJigdNames(all)
		if err != nil {
			return struct{}{}, err
		}
		importing, err := s.q.ListImportingJigdNames(all)
		if err != nil {
			return struct{}{}, err
		}
		// La dirección que dejó libre un proyecto traspasado está reservada: un proyecto de jig con ese nombre no se registra aquí.
		moved, err := s.q.ListRedirectSlugs(all, s.org.ID)
		if err != nil {
			return struct{}{}, err
		}
		// Lo ya registrado, en cualquier organización: una segunda fila privada aquí impediría abrirlo en jig.
		projects, err := s.q.ListAllProjects(all)
		if err != nil {
			return struct{}{}, err
		}
		// Lo borrado del todo que un respaldo de jig trajo de vuelta se está volviendo a borrar: no se registra otra vez.
		gone, err := s.deletedInJig(ctx)
		if err != nil {
			return struct{}{}, err
		}
		for _, n := range slices.Concat(reserved, importing, moved, gone) {
			skip[nombres.Key(n)] = true
		}
		for _, p := range projects {
			skip[nombres.Key(p.JigdProject)] = true
			if p.OrgID == s.org.ID { // una fila desligada conserva su nombre corto: el proyecto nuevo de jig no cabe con él
				skip[nombres.Key(p.Slug)] = true
			}
		}
		for _, n := range list.Projects {
			if skip[nombres.Key(n)] {
				continue
			}
			if _, err := s.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: s.org.ID, Slug: n, Name: n, JigdProject: n, Visibility: "private"}); err != nil {
				return struct{}{}, err
			}
		}
		s.adoptOrigins(ctx, list) // copias hechas fuera de jighub (P6): jig dice de dónde vienen
		return struct{}{}, nil
	})
	return err
}

// Bootstrap hace la sincronización inicial; si jigd no responde, lo anota y sigue (se reintenta al pedir /proyectos).
func (s *Server) Bootstrap(ctx context.Context) {
	s.refreshJigNames(ctx)
	if err := s.syncProjects(ctx); err != nil {
		slog.Warn("no se pudieron registrar los proyectos de jigd todavía", "error", err)
	}
	// En la nube, tampoco sesiones abiertas con un SSO que no puso la administración.
	if err := s.auth.CloseOrdinarySSO(ctx); err != nil {
		slog.Error("no se pudieron cerrar las sesiones del SSO que ya no sirve", "error", err)
	}
	s.accounts.RefreshHeld(ctx) // antes de atender: lo que quedó en duda sigue sin tocarse
	s.accounts.EnsurePersonalSpaces(ctx)
	// Antes de atender: en la nube no queda ningún plan de pago conseguido sin pagar.
	if _, err := s.billing.RevokeUnpaid(ctx); err != nil {
		slog.Error("no se pudieron retirar los planes de pago sin cobro", "error", err)
	}
}

// refreshBudget es lo más que dura una puesta al día del índice pedida por una página; la página espera solo pagePatience.
const refreshBudget = 6 * time.Second

func (s *Server) refresh(ctx context.Context, p store.Project) error {
	key := "refresh:" + s.llave(ctx, p)
	_, err := memo(s.cache, key, 2*time.Second, func() (struct{}, error) {
		// Una historia de cien mil cambios sin indexar no cabe en una página: aquí se avanza un rato y el resto lo sigue la cola.
		return struct{}{}, s.catching.wait(ctx, key, pagePatience, refreshBudget, func(wctx context.Context) error {
			_, _, err := index.Refresh(wctx, s.q, s.jd, p)
			return err
		})
	})
	return err
}

// --- respuestas ---

type ctxFragment struct{}

// fragment pinta un trozo de página que se refresca solo: sin lo que cuesta la cabecera, que no va en él.
func (s *Server) fragment(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	s.render(w, r.WithContext(context.WithValue(r.Context(), ctxFragment{}, true)), status, c)
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	r = afterTimeout(r) // una página a medias por el plazo se pinta igual (freno_codigo.go)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" { // las respuestas con secretos ya pusieron no-store
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	if r.Context().Value(ctxFragment{}) == nil { // el contador y los accesos nuevos van en la cabecera, que un trozo no lleva
		r = s.conCabecera(r) // entrada.go
	}
	r = r.WithContext(context.WithValue(r.Context(), vbase.CtxNotice{}, s.gate.State(r.Context()).BannerIn(r.Context())))
	r = r.WithContext(ui.WithSignInNotice(r.Context(), s.signInNotice)) // aviso_entrada.go
	r = s.withAnnouncement(r)
	r = s.withOrgNotice(r)
	r = s.conResponsables(r)
	r = s.withNews(r) // novedades_marca.go
	// Se pinta entero antes de responder: si una plantilla entra en pánico, sale la página de error y no media página con un 200.
	var page bytes.Buffer
	if err := c.Render(r.Context(), &page); err != nil {
		slog.ErrorContext(r.Context(), "render", "ruta", r.URL.Path, "error", err)
	}
	cuerpo := primeraPintura(w.Header(), r, page.Bytes()) // estilos.go
	w.WriteHeader(seMuestra(w.Header(), r, status))
	_, _ = w.Write(cuerpo)
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// notFound es la misma página para lo que no existe y para lo que no se puede ver. Sin sesión ofrece entrar y volver a la
// misma dirección (volver.go). A quien llega de un aviso lo lleva directo (aviso_sin_sesion.go).
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if s.networkWall(w, r) || s.noticeToLogin(w, r) {
		return
	}
	detail := textos.ProyectoVariosNoExisteONoAcceso.T(r.Context())
	vm := s.errorVM(r, http.StatusNotFound, textos.ProyectoVariosNoEncontramosPagina.T(r.Context()), detail+textos.ProyectoVariosRevisaDireccion.T(r.Context()), "")
	if vm.User == nil && htmxWrite(r) { // en un proyecto privado, sin sesión el envío acaba aquí
		s.toLogin(w, r)
		return
	}
	if vm.User != nil { // la misma frase para lo ajeno y lo inexistente: solo habla de la cuenta de quien mira
		vm.Detail = textos.ProyectoVariosCuentaSinAcceso.T(r.Context(), vm.User.Handle) + vbase.OtherAccountIn(r.Context())
	} else {
		vm.Detail = detail + textos.ProyectoVariosEntraParaVerlo.T(r.Context())
	}
	s.renderError(w, r, vm)
}

func isLimited(err error) bool {
	_, limited := jigd.Limited(err)
	return limited
}

// refusedStatus es el estado HTTP de una negativa de jig que la persona puede entender o resolver; 0 si es un fallo.
func refusedStatus(err error) int {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return 0
	}
	if errors.Is(je, authz.ErrDiskFull) {
		return http.StatusServiceUnavailable
	}
	return map[string]int{"Forbidden": http.StatusForbidden, "Busy": http.StatusServiceUnavailable, "Conflict": http.StatusConflict,
		"Closed": http.StatusConflict, jigd.CodeClobber: http.StatusConflict, "QuotaExceeded": http.StatusRequestEntityTooLarge}[je.Code]
}

// jigdFail traduce un error de jigd a una página que dice el problema y la salida.
func (s *Server) jigdFail(w http.ResponseWriter, r *http.Request, err error) {
	var mem *tope.MemoryError
	switch {
	case clientGone(r.Context()) && !jigd.MaybeDone(err): // una escritura sin respuesta se sigue registrando abajo
		slog.InfoContext(r.Context(), "quien pidió se fue antes de la respuesta", "ruta", r.URL.Path, "error", err)
		w.WriteHeader(statusClientGone)
	case sobrecarga.TimedOut(r.Context()): // s.fail dice que fue el plazo
		s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoVariosTardoDemasiado.T(r.Context()), sobrecarga.Code.TimeoutMessageIn(r.Context()))
	case errors.As(err, &mem): // no es de jig: no hubo sitio en la memoria para este trabajo (tope.Heavy)
		mem.SetHeader(w.Header())
		s.fail(w, r, mem.Status(), textos.ProyectoVariosNoSeHizo.T(r.Context()), mem.UserMessageIn(r.Context()))
	case jigd.IsNotFound(err):
		slog.Warn("jig no encontró el dato", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusNotFound, textos.ProyectoVariosNoEncontramosEso.T(r.Context()), textos.ProyectoVariosBorradoOMalEscrito.T(r.Context()))
	case jigd.MaybeDone(err): // una escritura sin respuesta: no se afirma que no se hizo
		slog.ErrorContext(r.Context(), "jigd no contestó a una escritura", "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoVariosNoSabemosSiSeHizo.T(r.Context()), jigd.PlainIn(r.Context(), err))
	case errors.Is(err, jigd.ErrUnavailable):
		slog.ErrorContext(r.Context(), "jigd no responde", "error", err)
		detail := textos.ProyectoVariosNoLeerAhora.T(r.Context())
		reads := r.Method == http.MethodGet || r.Method == http.MethodHead
		if reads {
			detail = textos.ProyectoVariosNoLeerAhoraRecarga.T(r.Context())
		}
		var operator string
		if s.jigFolders() {
			operator = textos.ProyectoVariosCompruebaJigd.T(r.Context(), err.Error())
		}
		vm := s.errorVM(r, http.StatusServiceUnavailable, textos.ProyectoVariosNoResponde.T(r.Context()), detail, operator)
		vm.Retry = reads
		s.renderError(w, r, vm)
	case errors.Is(err, pgx.ErrNoRows):
		s.notFound(w, r)
	case isLimited(err): // jig rechaza por el tope y los reintentos no bastaron
		after, _ := jigd.Limited(err)
		if after > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(after.Seconds())))
		}
		s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoVariosDemasiadaGente.T(r.Context()), jigd.PlainIn(r.Context(), err))
	case refusedStatus(err) != 0: // jig contestó que no a lo que se pidió: se dice qué pasó, no es un fallo nuestro
		s.fail(w, r, refusedStatus(err), textos.ProyectoVariosNoSeHizo.T(r.Context()), jigd.PlainIn(r.Context(), err))
	default:
		slog.Error("error al leer de jigd", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusBadGateway, textos.ProyectoVariosNoPudimosLeerProy.T(r.Context()), err.Error())
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	out := map[string]any{"mode": s.cfg.Mode}
	// Solo informa: un respaldo atrasado no hace que nadie reinicie jighub.
	if dir := strings.TrimSpace(os.Getenv("JIGHUB_BACKUP_STATUS_DIR")); dir != "" {
		out["respaldo"] = estadoRespaldo(dir, time.Now())
		if v := estadoVigilancia(dir, time.Now()); v != "" {
			out["vigilancia"] = v
		}
	}
	code := http.StatusOK
	if err := s.pool.Ping(ctx); err != nil {
		out["db"] = "caída" // idioma: no
		code = http.StatusServiceUnavailable
	} else {
		out["db"] = "ok"
	}
	if err := s.jd.Call(ctx, "ping", nil, nil); err != nil {
		out["jigd"] = "caído" // idioma: no
		code = http.StatusServiceUnavailable
	} else {
		out["jigd"] = "ok"
	}
	if s.queueUp != nil { // solo informa: el supervisor se encarga de reiniciar la cola, no hace falta que el contenedor se reinicie por ella
		out["cola"] = map[bool]string{true: "ok", false: "caída"}[s.queueUp()] // idioma: no
	}
	s.discoEn(out)
	s.writeJSON(w, code, out)
}
