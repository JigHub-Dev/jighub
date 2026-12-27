// Package api es la API REST de jighub (/api/v1). Se autentica con tokens (`Authorization: Bearer jh_pat_…`), nunca con
// cookies, y decide todo con authz.Can: lo que un token ve y hace es lo que su titular puede, recortado por su alcance.
// Sin cabecera de autorización se lee como un anónimo: solo proyectos públicos.
//
// Errores: {"error": {"code": "...", "message": "..."}} con el código HTTP que corresponde. Un proyecto que el actor no
// puede leer responde 404, igual que uno que no existe.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/apiusage"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/bitacora"
	"jighub/internal/claves"
	"jighub/internal/comprobar"
	"jighub/internal/congelacion"
	"jighub/internal/cuentas"
	"jighub/internal/db"
	"jighub/internal/esperapormi"
	"jighub/internal/estadisticas"
	"jighub/internal/histlineas"
	"jighub/internal/idempotencia"
	"jighub/internal/informeuso"
	"jighub/internal/integridad"
	"jighub/internal/jobs"
	"jighub/internal/oauthsrv"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/presupuesto"
	"jighub/internal/purgados"
	"jighub/internal/quota"
	"jighub/internal/resumenrev/cargar"
	"jighub/internal/ritmo"
	"jighub/internal/runners"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/topesagente"
	"jighub/internal/wiki"
)

// Deps son las dependencias de la API.
type Deps struct {
	Q       store.Querier
	Authz   *authz.Authorizer
	Tokens  *tokens.Service
	BaseURL string
	// Quota da el plan y el uso de una organización (GET /orgs/{org}). nil: no se muestran.
	Quota *quota.Service
	// Peticiones por minuto: por token (600 si es 0) y por IP para quien no manda token (60 si es 0).
	TokenPerMinute int
	// AccountPerMinute es el techo de una persona con todos sus tokens y agentes (ritmo.DefaultAccount si es 0).
	AccountPerMinute int
	// Version sale en info.version de la especificación OpenAPI.
	Version       string
	AnonPerMinute int
	// Accounts hace las mutaciones de proyectos (cuentas.go): crear y cambiar nombre y descripción. nil: esas rutas contestan 503.
	Accounts *accounts.Service
	// Apps es el directorio de aplicaciones (aplicaciones.go). nil: esas rutas contestan 503.
	Apps *oauthsrv.Service
	// Sessions son las sesiones y aparatos de la cuenta (aparatos.go). nil: esas rutas contestan 503.
	Sessions *aparatos.Service
	// Activity dice qué hizo un agente (agente_actividad.go). nil: esas rutas contestan 503.
	Activity *bitacora.Service
	// Runners pregunta a jigd por las máquinas antes de enseñarlas (maquinas_estado.go). nil: salen con lo anotado.
	Runners *runners.Service
	// DB y SecretKey (la clave maestra) guardan las `Idempotency-Key` (idempotencia.go, commits.go).
	DB        store.DBTX
	SecretKey []byte
}

// API es el manejador de /api/v1.
type API struct {
	d     Deps
	au    *audit.Recorder
	mux   *http.ServeMux
	iss   IssueTools         // issues.go
	auto  AutomationTools    // automatizaciones.go
	prop  ProposalTools      // propuestas.go
	rel   ReleaseTools       // versiones.go
	forks ForkTools          // derivados.go
	whole ProjectExportTools // exportar_proyecto.go
	// agentLimits son los topes por agente (topes_agente.go).
	agentLimits *topesagente.Service
	consumption ConsumptionTools // consumo.go
	budgets     *presupuesto.Service
	pkg         PackageTools       // Paquetes (paquetes.go)
	checks      CheckTools         // checks.go
	dep         DeploymentTools    // despliegues.go
	leaks       *claves.Service    // claves.go
	com         CommunityTools     // comunidad.go: bloqueos, interruptor y límites en las escrituras
	wiki        *wiki.Service      // wiki.go
	purged      *purgados.List     // avisos.go
	waiting     *esperapormi.Cache // espera_por_mi.go: la cuenta de lo que espera, medio minuto
	mailOn      bool               // hoy.go: la instalación envía correo
	t           Tools              // tools.go
	sites       SiteTools          // sitios.go: solo con dominio de sitios
	health      HealthSource       // salud.go: comprobaciones de la instalación
	files       IssueFileTools     // issues_archivo.go
	images      IssueImageTools    // issues_imagenes.go: solo con JIGHUB_ISSUE_IMAGES

	support func(context.Context) string // soporte.go: el informe de soporte

	integrity    func(context.Context) integridad.Informe // integridad.go
	integrityJob integridad.Fondo                         // integridad_fondo.go

	mailTest func(context.Context, string) []comprobar.Resultado // correo_prueba.go

	jobsControl jobs.Control // trabajos_fondo.go

	accountList func(context.Context, cuentas.Filtro) ([]cuentas.Cuenta, error) // accesos.go
	// registration cuenta quién puede crear una cuenta (altas.go).
	registration func(context.Context) (RegistrationStatus, error)

	// fixed lee de jig recordando lo que cuelga de un @N (resumen_revision.go).
	fixed func(store.Project) cargar.CrossJD

	projectImage ProjectImageTools // proyectos_imagen.go
	design       DesignTools       // diseno.go
	archive      ArchiveTools      // archivo_codigo.go
	avatar       AvatarTools       // foto_perfil.go

	reviewTools func() accounts.ReviewTools // revision_de_accesos.go

	// figures recuerda un minuto las estadísticas calculadas (estadisticas.go).
	figures estadisticas.Guardadas
	// plantillas_proyecto.go; nil: esas rutas contestan 503.
	onb *onboarding.Service
	lim *limiter
	// commits.go: ritmo de `POST …/commits`.
	commitLim   *limiter
	usage       *apiusage.Recorder // uso.go; nil: no se cuenta
	idem        idempotencia.Store // `Idempotency-Key` (idempotencia.go, commits.go)
	analysisLim *limiter           // envíos de informes por proyecto (analisis.go)
	routes      []string

	// orgPerMinute es el tope por organización del modo cloud (limite_org.go).
	orgPerMinute int
	// orgAgentsPerMinute es el cupo común de los agentes de cada organización (limite_ritmo.go).
	orgAgentsPerMinute int

	gate entryGate // horarios.go: nil, sin frenos

	freeze *congelacion.Service // congelacion.go: nil, sin ventanas

	specMu sync.Mutex
	spec   *Spec // la especificación resuelta; se descarta si se registra otra ruta
	// sources importa issues de otro sitio (issues_importar.go).
	sources IssueSourceTools
	// migrations es /migrar por la API (migraciones.go).
	migrations   MigrationTools
	jigAccess    JigAccess    // primeros_pasos.go
	accountSteps AccountSteps // bienvenida.go
	// maintenance es el interruptor del mantenimiento (mantenimiento.go).
	maintenance MaintenanceSwitch
	// limits son los límites de peticiones que cambia quien administra (limite_instalacion.go); nil: rige la configuración.
	limits *ritmo.Live
	// usageReport arma el informe de uso (uso_instalacion.go).
	usageReport func(context.Context, int) (informeuso.Informe, error)
	// metering resume la medición de un mes (medicion_instalacion.go).
	metering func(context.Context, time.Time) (informeuso.Medicion, error)
	help     HelpSource // ayuda.go
	// instanceCaps son los topes de toda la instalación (topes_instalacion.go).
	instanceCaps InstanceCapsStore
	// serviceStatus es la página de estado del servicio (estado_instalacion.go).
	serviceStatus ServiceStatusTools
	// backups son el estado y el pedido de respaldos (respaldos_instalacion.go).
	backups BackupTools
	// leftovers son las importaciones sin terminar (importaciones_instalacion.go).
	leftovers ImportLeftoverTools
	// setupSteps arma los primeros pasos de la instalación (pasos_instalacion.go).
	setupSteps func(context.Context, authz.Actor) ([]SetupStep, error)
	// Las esperas de «?wait=» en los eventos (eventos_espera.go).
	waits    eventWaits
	stopping context.Context

	// dispatch es por donde entra cada lectura de GET /api/v1/batch (lecturas_juntas.go).
	dispatch http.Handler

	// followed es la autoría ya seguida de cada versión (autoria_movidas.go).
	followed *histlineas.Results
}

// handle registra una ruta y la anota: el documento OpenAPI y su prueba salen de esta lista.
func (a *API) handle(pattern string, h http.HandlerFunc) {
	if pattern != "/api/v1/" {
		a.routes = append(a.routes, pattern)
		a.specMu.Lock()
		a.spec = nil
		a.specMu.Unlock()
	}
	if strings.HasPrefix(pattern, "GET /api/v1/projects/{org}/{project}") {
		h = a.followMoved(h)
	}
	switch { // nombres que cambiaron (renombrar.go): antes de mirar si el proyecto se movió
	case strings.HasPrefix(pattern, "GET /api/v1/projects/{org}/"), strings.HasPrefix(pattern, "GET /api/v1/orgs/{org}"):
		h = a.followRenamedOrg(h)
	case strings.HasPrefix(pattern, "GET /api/v1/users/{user}"):
		h = a.followRenamedUser(h)
	}
	a.mux.HandleFunc(pattern, h)
}

// Routes lista los patrones registrados («GET /api/v1/user»), en orden de registro.
func (a *API) Routes() []string { return append([]string{}, a.routes...) }

// New arma las rutas.
func New(d Deps) *API {
	if d.TokenPerMinute <= 0 {
		d.TokenPerMinute = defaultTokenPerMinute
	}
	if d.AccountPerMinute <= 0 {
		d.AccountPerMinute = ritmo.DefaultAccount
	}
	if d.AnonPerMinute <= 0 {
		d.AnonPerMinute = defaultAnonPerMinute
	}
	a := &API{d: d, au: audit.New(d.Q), mux: http.NewServeMux(), lim: newLimiter(time.Minute), orgAgentsPerMinute: d.TokenPerMinute,
		idem: idempotencia.Store{DB: d.DB, Master: d.SecretKey}, waiting: esperapormi.NewCache(), followed: histlineas.NewResults(maxFollowed)}
	a.handle("GET /api/v1/user", a.need(a.user))
	a.handle("GET /api/v1/instance/health", a.need(a.instanceHealth)) // salud.go
	a.handle(uploadInfoRoute, a.need(a.uploadInfo))                   // subida.go
	a.handle("GET /api/v1/orgs", a.need(a.orgs))
	a.handle("GET /api/v1/orgs/{org}", a.need(a.org))
	a.handle("GET /api/v1/orgs/{org}/members", a.need(a.members))
	a.handle("GET /api/v1/orgs/{org}/swarm/work", a.need(a.orgWork))
	a.registerTeams()               // equipos.go
	a.registerTeamWrites()          // equipos_gestion.go
	a.registerTeamJoins()           // equipos_peticiones.go
	a.registerOrgAnnouncement()     // aviso_org.go
	a.registerProjectAnnouncement() // anuncio_proyecto.go
	a.registerPendingInvites()      // invitaciones_pendientes.go
	a.handle(customRolesRoute, a.need(a.customRoles))
	a.handle("GET /api/v1/orgs/{org}/outside-collaborators", a.need(a.outsideCollaborators))
	a.registerOutsideRemove()     // externos_quitar.go
	a.registerIssueTypes()        // tipos_de_issue.go
	a.registerOrgVisibility()     // visibilidad_org.go
	a.registerProjectLeave()      // proyecto_salir.go
	a.registerAccessRequests()    // accesos_peticiones.go
	a.registerOrgAccessRequests() // org_peticiones.go
	a.handle("GET /api/v1/orgs/{org}/projects", a.any(a.orgProjects))
	a.handle("GET /api/v1/projects", a.any(a.projects))
	a.handle("GET /api/v1/projects/{org}/{project}", a.any(a.project))
	a.registerAccounts()
	a.registerHours()
	a.registerRules()
	a.registerMemberPrivileges()
	a.registerNewProjects() // ajustes_proyectos_nuevos.go
	a.registerProperties()
	a.registerSettingsCopy()
	a.registerAutolinks()
	a.registerAuthorship()
	a.registerStats()
	a.registerReliability() // estadisticas_fiabilidad.go
	a.registerTraffic()
	a.registerCodeSearch()
	a.registerSymbolUses()
	a.registerExternalDefinitions()
	a.registerGlobalSymbols()
	a.registerImpact()
	a.registerWhy() // porque_codigo.go
	a.registerChangeSearch()
	a.registerTicketSearch()
	a.registerDiscussionSearch()
	a.registerQuestionSearch()      // busqueda_preguntas.go
	a.registerChangeCommentSearch() // busqueda_comentarios_cambios.go
	a.registerSavedReplies()
	a.registerReplyTemplates() // plantillas_respuesta.go
	a.registerSavedSearches()
	a.registerSummaries()    // resumenes.go
	a.registerVisits()       // visitas.go
	a.registerPins()         // fijados.go
	a.registerParticipants() // participantes.go
	a.registerReminders()    // recordatorios.go
	a.registerUnread()       // pendientes.go
	a.registerCommunity()
	a.registerApps()
	a.registerProjectTemplates()
	a.registerPushMirror()
	a.registerFreeze()
	a.registerToday()
	a.registerAgentLimits() // topes_agente.go
	a.registerSupport()     // soporte.go
	a.registerIntegrity()
	a.registerMailTest()
	a.registerInstanceAnnouncement()
	a.registerInstanceJobs()
	a.registerMaintenance()         // mantenimiento.go
	a.registerInstanceLimits()      // limite_instalacion.go
	a.registerInstanceAlerts()      // alertas_instalacion.go
	a.registerInstanceUsage()       // uso_instalacion.go
	a.registerServiceStatus()       // estado_instalacion.go
	a.registerInstanceBackups()     // respaldos_instalacion.go
	a.registerInstanceSites()       // sitios_instalacion.go
	a.registerInstanceSetup()       // pasos_instalacion.go
	a.registerAccountLimits()       // topes_cuenta.go
	a.registerImportLeftovers()     // importaciones_instalacion.go
	a.registerAppReviews()          // aplicaciones_instalacion.go
	a.registerInstanceSuspensions() // suspensiones_instalacion.go
	a.registerInstanceMetering()    // medicion_instalacion.go
	a.registerInactiveAccounts()    // cuentas_inactivas.go
	a.registerSignInNotice()        // aviso_entrada.go
	a.registerInstanceCaps()        // topes_instalacion.go
	a.registerInstanceAccounts()
	a.registerAccountState()   // cuentas_estado.go
	a.registerAvatar()         // foto_perfil.go
	a.registerRegistration()   // altas.go
	a.registerInstanceOrgs()   // organizaciones_instalacion.go
	a.registerInstanceQuotas() // cuotas_instalacion.go
	a.registerAccountSessions()
	a.registerOwnToken()       // token_propio.go
	a.registerHeldRevoke()     // credenciales_filtradas.go
	a.registerCredentialUses() // usos_credenciales.go
	a.registerUserBlocks()     // bloqueos_personas.go
	a.registerNotifySettings() // ajustes_avisos.go
	a.registerAgentControl()
	a.registerAgentPauseAll()
	a.registerHalt()
	a.registerSwarmReport() // parte.go
	a.registerOrgSwarm()    // enjambre_org.go
	a.registerStalls()      // atascos.go
	a.registerSwarmReady()  // listo.go
	a.registerAgentReport() // parte_agente.go
	a.registerAgentOverview()
	a.registerAgentActivity() // agente_actividad.go
	a.registerResume()        // retomar.go
	a.registerUsage()
	a.registerTokenUsage()   // gasto.go
	a.registerIssueSources() // issues_importar.go
	a.registerMigrations()   // migraciones.go
	a.registerFirstSteps()   // primeros_pasos.go
	a.registerAccountSteps() // bienvenida.go

	a.registerAccessReports()  // informe_de_accesos.go
	a.registerAccessReview()   // revision_de_accesos.go
	a.registerMembersExport()  // miembros_exportar.go
	a.registerOrgTokenAccess() // accesos_org.go
	a.registerRateLimit()      // limite_consulta.go
	a.registerConsumption()    // consumo.go
	a.registerHelp()           // ayuda.go
	a.registerHere()           // que_puedo.go
	a.registerHereOrg()        // que_puedo_org.go
	a.handle("GET /api/v1/openapi.json", a.any(a.serveSpec))
	a.handle("/api/v1/", a.notFound)
	return a
}

// notFound contesta lo que no tiene ruta: 405 con Allow si la dirección existe con otros métodos, 404 si no.
func (a *API) notFound(w http.ResponseWriter, r *http.Request) {
	var allow []string
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if m == r.Method {
			continue
		}
		probe := r.Clone(r.Context())
		probe.Method = m
		if _, pat := a.mux.Handler(probe); pat != "" && pat != "/api/v1/" {
			allow = append(allow, m)
		}
	}
	if len(allow) > 0 {
		w.Header().Set("Allow", strings.Join(allow, ", "))
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", "Ese método no existe en esta ruta. Admite: "+strings.Join(allow, ", ")+".")
		return
	}
	fail(w, http.StatusNotFound, "not_found", "Esa ruta de la API no existe. Las que hay están en /api/v1/openapi.json.")
}

// ServeHTTP implementa http.Handler. Toda respuesta lleva X-Request-Id; las lecturas llevan ETag y Cache-Control (core.go).
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Vary", "Authorization")
	id := obs.RequestID(r.Context()) // el mismo con que sale en el registro
	if id == "" {
		id = newRequestID()
	}
	h.Set("X-Request-Id", id)
	bw := &bufWriter{w: w, h: h}
	bw.lang = askedLanguage(r)
	defer bw.release() // hasta que la respuesta termina de salir
	if br, cancel, inside := bounded(bw, r); inside {
		defer cancel()
		r = br
		a.counted(bw, r)
	}
	bw.flush(w, r)
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	failDetails(w, status, code, msg, nil)
}

// failDetails es fail con `error.details`: datos del fallo que un programa puede leer sin interpretar el mensaje.
func failDetails(w http.ResponseWriter, status int, code, msg string, details any) {
	base := msg
	if status == http.StatusNotFound {
		if what, d := policyFor(w, msg); d != nil { // politicas_noes.go
			msg, details = what, d
		} else {
			msg = hinted(w, msg) // errores_accionables.go
		}
	}
	if status == http.StatusForbidden {
		msg = whatNow(w, code, askResponsible(w, msg))
	}
	if status == http.StatusForbidden || status == http.StatusPaymentRequired {
		msg, details = withAsk(w, code, msg, details) // errores_accionables.go
	}
	msg = translated(w, status, base, msg)
	w.WriteHeader(status)
	body := errorBody(w.Header().Get("X-Request-Id"), code, msg)
	body.Error.Details = details
	_ = json.NewEncoder(w).Encode(body)
}

func ok(w http.ResponseWriter, v any) {
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}

// okDiff es ok para respuestas con el texto de un diff: sin escapar <, > y &, que en código multiplican el tamaño por seis.
func okDiff(w http.ResponseWriter, v any) {
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// caller es quien hace la petición ya autenticado.
type caller struct {
	actor authz.Actor
	token *tokens.Principal
	// payer es contra quién cuentan los límites de quien lleva el token; payerOrg dice si es una organización.
	payer    uuid.UUID
	payerOrg bool
	ip       string
}

func ipOf(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}

// tokenExpiryHeader dice cuándo vence (RFC 3339) el token largo con el que se entró, cuando le quedan menos de
// tokenExpiryWarning: quien lo usa se entera mientras todavía sirve. La leen jh (internal/terminal/vence.go) y los programas.
const (
	tokenExpiryHeader  = "Jighub-Token-Expires"
	tokenExpiryWarning = 7 * 24 * time.Hour
)

// authedKey guarda en la petición a quien ya se identificó.
type authedKey struct{}

// authenticate lee el token de la cabecera. Sin cabecera, anónimo; con cabecera mala, 401 (nunca se «degrada» a
// anónimo: quien manda un token roto debe enterarse).
func (a *API) authenticate(w http.ResponseWriter, r *http.Request) (caller, bool) {
	// followMoved ya la identificó y le descontó el ritmo.
	if c, done := r.Context().Value(authedKey{}).(caller); done {
		remember(w, c)
		a.rememberLanguage(w, r, c)
		a.rememberPolicy(w, r, c)
		return c, true
	}
	c := caller{actor: authz.Anonymous(), ip: ipOf(r)}
	if r.URL.RawQuery != "" && (r.URL.Query().Has("access_token") || r.URL.Query().Has("token")) {
		fail(w, http.StatusBadRequest, "invalid_request", "Los tokens van en la cabecera Authorization, nunca en la dirección.")
		return c, false
	}
	h := r.Header.Get("Authorization")
	inner, internal := r.Context().Value(internalKey{}).(internalCaller)
	if internal {
		c.actor, c.token, c.ip = inner.pr.Actor, &inner.pr, inner.ip
		c.payer, c.payerOrg = a.payer(r.Context(), inner.pr)
	} else if h != "" {
		scheme, raw, found := strings.Cut(h, " ")
		if !found || !strings.EqualFold(scheme, "Bearer") {
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
			fail(w, http.StatusUnauthorized, "unauthorized", "Usa Authorization: Bearer <token>.")
			return c, false
		}
		pr, err := a.d.Tokens.Authenticate(r.Context(), strings.TrimSpace(raw), c.ip)
		if errors.Is(err, tokens.ErrAgentPaused) { // token bueno: ni cuenta como intento ni se anota cada reintento
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub", error="invalid_token"`)
			fail(w, http.StatusUnauthorized, "agent_paused", tokens.PausedMessage)
			return c, false
		}
		if err != nil {
			if errors.Is(err, tokens.ErrInvalidToken) {
				tope.Refused(r.Context(), tope.ByHeader)
				// Quien prueba tokens al azar tiene el ritmo de un anónimo, y pasado el tope ya no llena la auditoría.
				if retry, allowed := a.BadToken(c.ip); !allowed {
					obs.CountRateLimited(obs.LimiterAPI)
					tope.SetRetryAfter(w.Header(), retry)
					failDetails(w, http.StatusTooManyRequests, "rate_limited", fmt.Sprintf("Demasiados tokens no válidos desde tu dirección (el máximo es %d por minuto); espera %s.", a.anonLimit(), tope.Wait(retry)),
						rateOf("bad_token", a.anonLimit(), time.Now().Add(retry), waitSeconds(retry)))
					return c, false
				}
				a.au.Log(r.Context(), audit.Event{Action: audit.TokenRejected, ResourceKind: "api", Result: audit.Denied, IP: c.ip, Detail: map[string]any{"ruta": r.URL.Path}})
				w.Header().Set("WWW-Authenticate", `Bearer realm="jighub", error="invalid_token"`)
				fail(w, http.StatusUnauthorized, "invalid_token", "El token no es válido, venció o se revocó. "+a.howToSignIn())
			} else {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo validar el token.")
			}
			return c, false
		}
		c.actor, c.token = pr.Actor, &pr
		c.payer, c.payerOrg = a.payer(r.Context(), pr)
		tope.Proven(r.Context(), tope.ByHeader, c.payer.String())
	}
	remember(w, c) // para decir dónde mirar si luego no está (errores_accionables.go)
	a.rememberLanguage(w, r, c)
	a.rememberPolicy(w, r, c)
	// El de una aplicación (OAuth) dura una hora y se renueva solo (oauthsrv.AccessTTL): ese no avisa.
	if t := c.token; t != nil && t.App == uuid.Nil && t.Token.ExpiresAt.Valid && time.Until(t.Token.ExpiresAt.Time) < tokenExpiryWarning {
		w.Header().Set(tokenExpiryHeader, t.Token.ExpiresAt.Time.UTC().Format(time.RFC3339))
	}
	if internal {
		return c, a.orgBudget(w, r, c)
	}
	if r.Pattern == rateLimitRoute { // consultar el cupo no gasta (limite_consulta.go)
		return c, true
	}
	var got rate
	if c.token != nil {
		got = a.spend(*c.token, c.payer, c.payerOrg)
	} else {
		got = a.count(tope.OriginKey(c.ip), a.anonLimit(), "Pasaste el límite de %d peticiones por minuto sin token desde tu dirección. Con un token el límite es mayor.")
	}
	rh := w.Header()
	if got.limit > 0 {
		rh.Set("X-RateLimit-Limit", strconv.Itoa(got.limit))
		rh.Set("X-RateLimit-Remaining", strconv.Itoa(got.rem))
		rh.Set("X-RateLimit-Reset", strconv.FormatInt(got.reset.Unix(), 10))
	}
	if !got.ok {
		obs.CountRateLimited(obs.LimiterAPI)
		wait := strconv.Itoa(max(int(time.Until(got.reset).Seconds())+1, 1))
		rh.Set("Retry-After", wait)
		scope := "token"
		if c.token == nil {
			scope = "anonymous"
		}
		if got.account {
			scope = "account"
		}
		failDetails(w, http.StatusTooManyRequests, "rate_limited", got.over+" Espera "+wait+" s.", rateOf(scope, got.limit, got.reset, atoi(wait)))
		return c, false
	}
	return c, a.orgBudget(w, r, c)
}

type handler func(w http.ResponseWriter, r *http.Request, c caller)

// any acepta anónimos (proyectos públicos); need exige un token.
func (a *API) any(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, ok := a.authenticate(w, r); ok && a.ssoAllows(w, r, c, true) && a.sectionOpen(w, r, c) {
			a.announceErrands(w, r, c)                 // recados.go
			a.readable(a.braked(h))(w, c.signed(r), c) // qué otros proyectos lee quien llama: citas (issues_entre_proyectos.go)
		}
	}
}

func (a *API) need(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := a.authenticate(w, r)
		if !ok {
			return
		}
		if c.actor.IsAnonymous() {
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
			fail(w, http.StatusUnauthorized, "unauthorized", "Esta ruta necesita un token: mándalo en «Authorization: Bearer <token>» (con «jh», «jh entrar»).")
			return
		}
		if !a.ssoAllows(w, r, c, false) || !a.reaches(w, r, c) || !a.writable(w, r, c) || !a.sectionOpen(w, r, c) {
			return
		}
		a.announceErrands(w, r, c) // recados.go
		a.readable(a.conditional(a.braked(a.idempotent(h))))(w, c.signed(r), c)
	}
}

// sectionOpen es la puerta común de las secciones que un proyecto puede apagar (docs/diseno/secciones-del-proyecto.md):
// decide por el patrón de la ruta. Solo contesta a quien puede leer el proyecto; al resto le responde la ruta, como siempre.
func (a *API) sectionOpen(w http.ResponseWriter, r *http.Request, c caller) bool {
	ss := secciones.API(r.Pattern)
	if len(ss) == 0 {
		return true
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		return true
	}
	p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	if errors.Is(err, pgx.ErrNoRows) {
		return true
	}
	if err != nil { // sin poder saber si está apagada no se deja pasar
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
		return false
	}
	sec, off := secciones.FirstOff(p, ss)
	locked := false
	if !off { // en solo lectura se lee todo y se frena lo que escribe
		sec, locked = secciones.Locked(p, ss, r.Method, r.Pattern)
	}
	if !off && !locked || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return true
	}
	if locked {
		fail(w, http.StatusForbidden, codeSectionReadOnly, sec.ReadOnlyText())
		return false
	}
	fail(w, http.StatusNotFound, "section_off", "Este proyecto tiene apagada la sección "+sec.Name()+".")
	return false
}

// codeSectionReadOnly: la sección está en solo lectura (docs/diseno/secciones-del-proyecto.md).
const codeSectionReadOnly = "section_read_only"

// signed deja en el contexto quién hace la petición, con los límites de su token: con eso decide el emisor de tokens hacia jigd.
func (c caller) signed(r *http.Request) *http.Request {
	ctx := authz.WithActor(r.Context(), func() authz.Actor { return c.actor })
	if c.token != nil {
		ctx = tope.ChargeTo(ctx, c.payer)
	}
	return r.WithContext(ctx)
}

func (a *API) deny(w http.ResponseWriter, r *http.Request, c caller, act authz.Action, kind, id string) {
	a.denyAfter("", w, r, c, act, kind, id)
}

// denyAfter es deny con una frase delante del mensaje, para cuando el permiso solo no explica el «no».
func (a *API) denyAfter(lead string, w http.ResponseWriter, r *http.Request, c caller, act authz.Action, kind, id string) {
	a.au.Log(r.Context(), audit.Event{Action: audit.AccessDenied, ResourceKind: kind, ResourceID: id, Result: audit.Denied, IP: c.ip,
		Detail: map[string]any{"acción": string(act), "origen": "api"}}.By(c.actor))
	msg, details := a.denialOf(c, act)
	if kind == "project" {
		msg, details = a.withOwnRole(r, c, act, id, msg, details)
	} else {
		msg, details = a.boundedForOrg(r, c, act, msg, details)
	}
	if details.Reason == "role" { // contar como nadie por una política no se arregla con un rol
		if what, d := a.orgPolicy(r, c); d != nil {
			msg, details = what+" "+d.How, denial{Permission: string(act), Reason: d.Reason, How: d.How}
		}
	}
	if c.actor.Unmarked && details.Reason == "role" {
		msg += " " + authz.NeedsAdminMark
	}
	failDetails(w, http.StatusForbidden, "forbidden", lead+msg, details)
}

// ---- formas de respuesta ----

type userJSON struct {
	ID          string        `json:"id"`
	Handle      string        `json:"handle"`
	DisplayName string        `json:"display_name"`
	Kind        string        `json:"kind"`
	Bio         string        `json:"bio,omitempty"`
	AvatarURL   string        `json:"avatar_url,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	Responsible *respJSON     `json:"responsible,omitempty"`
	Token       *tokenJSON    `json:"token,omitempty"`
	Orgs        []orgRoleJSON `json:"orgs,omitempty"`
	// Incomplete: lo que no se pudo leer; que orgs no venga no dice que no estés en ninguna.
	Incomplete []string `json:"incomplete,omitempty"`
}

type respJSON struct {
	Kind   string `json:"kind"` // user | org
	ID     string `json:"id"`
	Handle string `json:"handle,omitempty"`
}

type tokenJSON struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
	ProjectIDs  []string `json:"project_ids,omitempty"` // vacío: todos los proyectos del titular
	// DeployEnvironments son los únicos entornos en los que puede desplegar; vacío: en todos.
	DeployEnvironments []string  `json:"deploy_environments,omitempty"`
	ExpiresAt          time.Time `json:"expires_at"`
}

type orgRoleJSON struct {
	Slug string `json:"slug"`
	Role string `json:"role"`
}

type orgJSON struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Role      string    `json:"role,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// Plan y Usage solo salen en GET /orgs/{org} (ver plan.go).
	Plan  *planJSON            `json:"plan,omitempty"`
	Usage map[string]usageJSON `json:"usage,omitempty"`
	// DiscussionsProject es el proyecto del que salen las discusiones de la organización; solo en GET /orgs/{org} y si puedes
	// leerlo.
	DiscussionsProject string `json:"discussions_project,omitempty"`
	URL                string `json:"url,omitempty"` // la página web; va al crearlo
}

type projectJSON struct {
	ID          string `json:"id"`
	Org         string `json:"org"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	// ClosingInJig: ya no es público en jighub y jig aún no lo ha confirmado: allí puede seguir leyéndose.
	ClosingInJig bool `json:"closing_in_jig,omitempty"`
	// ClosedInJig: aquí es público pero en jig no se abre, porque otra organización de la instalación registró el mismo proyecto
	// de jig y no lo tiene público. Solo lo ve quien puede cambiar el proyecto.
	ClosedInJig bool `json:"closed_in_jig,omitempty"`
	// ReceiveOnly: proyecto enlazado (recibe `jig push`): aquí su código no se cambia. Solo en el detalle de un proyecto.
	ReceiveOnly bool     `json:"receive_only,omitempty"`
	JigProject  string   `json:"jig_project"`
	URL         string   `json:"url"`
	Role        string   `json:"role,omitempty"`
	Can         []string `json:"can,omitempty"`
	// Sections: qué secciones opcionales están encendidas (solo en el detalle de un proyecto).
	Sections *sectionsJSON `json:"sections,omitempty"`
}

type sectionsJSON struct {
	Issues      bool `json:"issues"`
	Wiki        bool `json:"wiki"`
	Discussions bool `json:"discussions"`
	// La sección se lee pero no admite escritura.
	WikiReadOnly        bool `json:"wiki_read_only,omitempty"`
	DiscussionsReadOnly bool `json:"discussions_read_only,omitempty"`
}

type memberJSON struct {
	Handle      string    `json:"handle"`
	DisplayName string    `json:"display_name"`
	Kind        string    `json:"kind"`
	Role        string    `json:"role"`
	JoinedAt    time.Time `json:"joined_at"`
}

func (a *API) userView(ctx context.Context, u store.User) userJSON {
	j := userJSON{ID: u.ID.String(), Handle: u.Handle, DisplayName: u.DisplayName, Kind: u.Kind, Bio: u.Bio, CreatedAt: u.CreatedAt.Time}
	if hash, err := a.d.Q.GetUserAvatarHash(ctx, u.ID); err == nil {
		j.AvatarURL = a.webURL("/avatar/" + hash)
	}
	if u.ResponsibleUserID != nil {
		r := &respJSON{Kind: "user", ID: u.ResponsibleUserID.String()}
		if ru, err := a.d.Q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
			r.Handle = ru.Handle
		}
		j.Responsible = r
	} else if u.ResponsibleOrgID != nil {
		r := &respJSON{Kind: "org", ID: u.ResponsibleOrgID.String()}
		if o, err := a.d.Q.GetOrg(ctx, *u.ResponsibleOrgID); err == nil {
			r.Handle = o.Slug
		}
		j.Responsible = r
	}
	return j
}

func (a *API) projectView(ctx context.Context, c caller, org store.Organization, p store.Project, detail bool) projectJSON {
	return a.projectViewWith(ctx, c, org, p, detail, a.d.Q.IsClosePending)
}

// closingInList es IsClosePending para una lista de proyectos: lee los cierres pendientes una sola vez, y solo si alguno no
// es público.
func (a *API) closingInList() func(context.Context, string) (bool, error) {
	var pending map[string]bool
	var err error
	return func(ctx context.Context, name string) (bool, error) {
		if pending == nil {
			pending = map[string]bool{}
			var names []string
			names, err = a.d.Q.ListPendingCloses(ctx)
			for _, n := range names {
				pending[n] = true
			}
		}
		return pending[name], err
	}
}

func (a *API) projectViewWith(ctx context.Context, c caller, org store.Organization, p store.Project, detail bool,
	closing func(context.Context, string) (bool, error)) projectJSON {
	j := projectJSON{ID: p.ID.String(), Org: org.Slug, Slug: p.Slug, Name: p.Name, Description: p.Description, Visibility: p.Visibility,
		JigProject: p.JigdProject, URL: strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug}
	if p.Visibility != authz.VisPublic {
		pending, err := closing(ctx, p.JigdProject)
		j.ClosingInJig = pending || err != nil // sin poder comprobarlo no se da por cerrado
	}
	if detail && p.Visibility == authz.VisPublic && a.d.Accounts != nil && !accounts.Replaced(p.JigdProject) &&
		(a.d.Authz.Can(ctx, c.actor, authz.ProjectSettings, authz.ProjectRes(p)) || a.d.Authz.Can(ctx, c.actor, authz.ProjectVisibility, authz.ProjectRes(p))) {
		public, err := a.d.Accounts.JigPublic(ctx, p.JigdProject)
		j.ClosedInJig = err == nil && !public
	}
	if detail {
		j.ReceiveOnly = p.JigdUnlinkedName == nil && a.t.JD.ReceiveOnlyNow(ctx, p.JigdProject)
		j.Sections = &sectionsJSON{Issues: !p.IssuesOff, Wiki: !p.WikiOff, Discussions: p.DiscussionsOn,
			WikiReadOnly: secciones.ReadOnly(p, secciones.Wiki), DiscussionsReadOnly: secciones.ReadOnly(p, secciones.Discussions)}
		if role, err := a.d.Authz.ProjectRole(ctx, c.actor, authz.ProjectRes(p)); err == nil {
			j.Role = string(role)
		}
		for _, act := range []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectDeploy, authz.ProjectApprove, authz.ProjectSettings} {
			if a.d.Authz.Can(ctx, c.actor, act, authz.ProjectRes(p)) {
				j.Can = append(j.Can, string(act))
			}
		}
	}
	return j
}

// ---- rutas ----

func (a *API) user(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	j := a.userView(r.Context(), u)
	if c.token != nil {
		t := c.token.Token
		tj := &tokenJSON{ID: t.ID.String(), Name: t.Name, Permissions: t.Permissions, ExpiresAt: t.ExpiresAt.Time, DeployEnvironments: t.DeployEnvironments}
		for _, id := range t.ProjectIds {
			tj.ProjectIDs = append(tj.ProjectIDs, id.String())
		}
		j.Token = tj
	}
	orgs, err := a.d.Q.ListOrgsForUser(r.Context(), u.ID)
	falta(r.Context(), &j.Incomplete, "tus organizaciones", err)
	for _, o := range orgs {
		if a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(o.ID)) {
			j.Orgs = append(j.Orgs, orgRoleJSON{Slug: o.Slug, Role: o.Role})
		}
	}
	ok(w, j)
}

func (a *API) orgs(w http.ResponseWriter, r *http.Request, c caller) {
	rows, err := a.d.Q.ListOrgsForUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las organizaciones.")
		return
	}
	out := []orgJSON{}
	var noSSO, noStrong []string // las propias que no salen, para decirlo
	for _, o := range rows {
		if a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(o.ID)) {
			out = append(out, orgJSON{ID: o.ID.String(), Slug: o.Slug, Name: o.Name, Role: o.Role, CreatedAt: o.CreatedAt.Time})
			continue
		}
		sso, strong, err := a.d.Authz.LeFalta(r.Context(), c.actor, o.ID, authz.OrgRead)
		if err != nil {
			slog.WarnContext(r.Context(), "api: no se supo qué le falta a la lista", "error", err) // idioma: no
		}
		if sso {
			noSSO = append(noSSO, o.Slug)
		}
		if strong {
			noStrong = append(noStrong, o.Slug)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug }) // la base las da por nombre y el cursor es el slug
	if pg, good := paginate(w, r, out, func(o orgJSON) string { return o.Slug }, ascKey); good {
		tellPending(w, noSSO, noStrong)
		ok(w, pg)
	}
}

// org resuelve la organización de la ruta y comprueba org.read. Quien no pertenece recibe 404.
func (a *API) org(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	role, _ := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID)
	j := orgJSON{ID: org.ID.String(), Slug: org.Slug, Name: org.Name, Role: string(role), CreatedAt: org.CreatedAt.Time}
	// El plan y el uso cuentan también lo privado: como en la web, solo para una persona que mantiene la organización, y no
	// por un token limitado a algunos proyectos.
	oneProject := c.actor.Token.ProjectBounded(org.ID)
	if c.actor.Kind != "agent" && role.AtLeast(authz.RoleMaintainer) && !oneProject {
		j.Plan, j.Usage = a.planAndUsage(r.Context(), org)
	}
	if p, on := accounts.OrgDiscussionsProject(r.Context(), a.d.Q, a.d.Authz, org, c.actor); on {
		j.DiscussionsProject = p.Slug
	}
	ok(w, j)
}

func (a *API) readableOrg(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil || !a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
			return org, false
		}
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return org, false
	}
	return org, true
}

func (a *API) members(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	f := accounts.MemberFilter{Text: r.URL.Query().Get("q"), Role: r.URL.Query().Get("role"), Kind: r.URL.Query().Get("kind")}
	if err := f.Valid(); err != nil {
		a.failAccounts(w, err)
		return
	}
	rows, err := a.d.Q.ListOrgMembers(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los miembros.")
		return
	}
	out := []memberJSON{}
	for _, m := range rows {
		if m.DisabledAt.Valid || !f.Matches(m.Handle, m.DisplayName, m.Kind, m.Role) {
			continue
		}
		out = append(out, memberJSON{Handle: m.Handle, DisplayName: m.DisplayName, Kind: m.Kind, Role: m.Role, JoinedAt: m.CreatedAt.Time})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Handle < out[j].Handle })
	if pg, good := paginate(w, r, out, func(m memberJSON) string { return m.Handle }, ascKey); good {
		ok(w, pg)
	}
}

func (a *API) orgProjects(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	visible, err := a.d.Authz.VisibleProjects(r.Context(), c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	visible, good := a.filterByProperties(w, r, c, org, visible)
	if !good {
		return
	}
	want := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var out []store.Project
	for _, p := range visible {
		if p.OrgID == org.ID && matchesProject(p, want) {
			out = append(out, p)
		}
	}
	// Sin búsqueda, no ver ningún proyecto y no ser de la organización es no encontrarla; buscando, puede no haber coincidencias.
	seen := len(out) > 0 || want != "" && slices.ContainsFunc(visible, func(p store.Project) bool { return p.OrgID == org.ID })
	if !seen && !a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		// A un miembro cuyo token falta por autorizar se le dice eso, como en las demás rutas de la organización.
		if shut, err := a.ssoShuts(r, c, org.ID); err == nil && shut {
			fail(w, http.StatusForbidden, "sso_required", ssoNeeded(a.d.BaseURL, org.Slug))
			return
		}
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	if pg, good := paginate(w, r, out, func(p store.Project) string { return p.Slug }, ascKey); good {
		views := a.projectViews(r.Context(), c, map[uuid.UUID]store.Organization{org.ID: org}, pg.Data)
		ok(w, Page[projectJSON]{Data: views, NextCursor: pg.NextCursor})
	}
}

// projectViews es projectView, sin detalle, de cada uno: sin detalle solo se pregunta por los cierres pendientes, y va una
// vez para toda la lista.
func (a *API) projectViews(ctx context.Context, c caller, orgs map[uuid.UUID]store.Organization, ps []store.Project) []projectJSON {
	closing := a.closingInList()
	out := make([]projectJSON, len(ps))
	for i, p := range ps {
		out[i] = a.projectViewWith(ctx, c, orgs[p.OrgID], p, false, closing)
	}
	return out
}

// orgsOf es la organización de cada proyecto de ps, todas leídas en una ida.
func (a *API) orgsOf(ctx context.Context, ps []store.Project) (map[uuid.UUID]store.Organization, error) {
	read := map[uuid.UUID]*store.Organization{}
	var reads []func(context.Context) error
	for _, p := range ps {
		id := p.OrgID
		if read[id] != nil {
			continue
		}
		o := &store.Organization{}
		read[id] = o
		reads = append(reads, func(ctx context.Context) (err error) { *o, err = a.d.Q.GetOrg(ctx, id); return })
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]store.Organization, len(read))
	for id, o := range read {
		out[id] = *o
	}
	return out, nil
}

// projects lista lo que se puede ver, de a una página leída de la base: el cursor es «organización/proyecto» del último.
func (a *API) projects(w http.ResponseWriter, r *http.Request, c caller) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	afterOrg, afterSlug, _ := strings.Cut(cursor, "/")
	rows, cut, err := a.d.Authz.VisibleProjectsPageCut(r.Context(), c.actor, afterOrg, afterSlug, limit+1) // uno de más: dice si sigue
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	orgs, err := a.orgsOf(r.Context(), rows)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	pg := Page[projectJSON]{Data: a.projectViews(r.Context(), c, orgs, rows)}
	if more {
		last := rows[len(rows)-1]
		next := encodeCursor(orgs[last.OrgID].Slug + "/" + last.Slug)
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	tellPending(w, a.slugsOf(r.Context(), cut.SSO), a.slugsOf(r.Context(), cut.DosPasos))
	ok(w, pg)
}

func (a *API) project(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	if sinLeer(w, r, err) {
		return
	}
	if err != nil || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	ok(w, a.projectView(r.Context(), c, org, p, true))
}
