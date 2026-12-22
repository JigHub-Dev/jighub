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
	"runtime/debug"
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
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/billing"
	"jighub/internal/checks"
	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/espacio"
	"jighub/internal/imgproxy"
	"jighub/internal/index"
	"jighub/internal/issueimport"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/migrate"
	"jighub/internal/notify"
	"jighub/internal/oauthsrv"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/releases"
	"jighub/internal/review"
	"jighub/internal/rls"
	"jighub/internal/runners"
	"jighub/internal/secretbox"
	"jighub/internal/social"
	"jighub/internal/sponsors"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/trunks"
	"jighub/internal/twofactor"
	"jighub/internal/web/ui"
	"jighub/internal/webhooks"
)

// Server reúne las dependencias de todas las rutas.
type Server struct {
	attaching  attachSlots     // subidas de adjuntos en marcha por cuenta
	photos     photoIndex      // qué cuentas tienen foto (foto.go)
	accessMail *accessMail     // alta y recuperación por correo (puerta.go); nil: sin correo saliente
	img        *imgproxy.Proxy // imágenes externas (README, notas, comentarios)
	designKey  []byte          // firma las imágenes de un diseño de perfil sin publicar
	cfg        config.Config
	acerca     acercaEstado // panel «Acerca de» de la portada (code_acerca.go)
	pool       *pgxpool.Pool
	q          store.Querier
	auth       *auth.Service
	authz      *authz.Authorizer

	twofactor   *twofactor.Service // segundo factor TOTP (dospasos.go)
	codeLimit   *limiter           // intentos de código por IP: 10 cada 5 minutos
	anonReports *limiter           // reportes sin cuenta por IP y hora (denunciar.go); nil: sin tope

	accounts *accounts.Service
	quota    *quota.Service   // límites de plan (modo cloud); en single no limita nada
	billing  *billing.Service // «Plan y facturación»
	tokens   *tokens.Service
	keys     *tokens.Keyring
	exch     *tokens.Exchanger
	oauth    *oauthsrv.Service // servidor OAuth 2.1 para aplicaciones de terceros y MCP (oauth.go)
	runners  *runners.Service  // registro de runners de jig (dispositivo.go)
	audit    *audit.Recorder
	api      *api.API
	social   *social.Registry
	boards   boardsState // Tableros de planificación (tableros.go)
	jd       *jigd.Client
	cache    *cache
	org      store.Organization
	limit    *limiter
	streams  liveState
	vivo     vivoDeps
	leader   func() bool              // este proceso hace el mantenimiento (SetLeader); nil: es el único
	jigNames atomic.Pointer[[]string] // los proyectos de jig según la última comparación buena
	apagado  apagado                  // drenado al apagarse (apagado.go)
	conv     *conv.Service
	unsubKey []byte // firma los enlaces de baja del correo (avisos_baja.go)
	com      *community.Service
	sp       *sponsors.Service // patrocinio simulado (patrocinio.go)
	labels   *labels.Service
	reviews  *review.Service
	props    *proposals.Service // Propuestas (propuestas.go)
	hooks    *webhooks.Service  // webhooks (webhooks.go)
	bridge   webhooks.Bridge
	trunks   *trunks.Service   // Troncos y Marcadores (troncos.go)
	rels     *releases.Service // Versiones (versiones.go)
	issues   *issues.Service
	jobs     *river.Client[pgx.Tx]
	onb      *onboarding.Service  // crear e importar proyectos (proyectos_nuevos.go)
	mig      *migrate.Service     // migrar un repositorio de otro sistema (migrar.go)
	imp      *issueimport.Manager // importar issues de GitHub y GitLab (issues_importar.go)
	impMu    sync.Mutex

	checks *checks.Service // estados de CI sobre un @N (checks.go)

	edicion edicionEstado // límites de la edición de archivos desde la web (code_edicion.go)
	subida  subidaEstado  // límites de la subida de archivos (code_subir.go)

	descargas descargasPuerta // topes y puestos de las descargas de código (code_descargas.go)

	queueUp func() bool // estado del supervisor de la cola (SetQueueHealth, operacion.go); nil si no hay supervisor

	dbMetricsOnce sync.Once // métricas que salen de la base (metricas_db.go)
	dbMetrics     *dbMetrics

	global   *http.ServeMux
	projects *http.ServeMux
	origin   string

	ssoKey []byte // deriva la clave de las direcciones de entrada SSO (sso_reserva.go)

	space *espacio.Service // tope de espacio por dueño (espacio.go)

	proxyWarned sync.Once // el aviso de un proxy sin declarar sale una vez (ip_cliente.go)
}

// Space es el tope de espacio por dueño; la cola reparte y avisa con él.
func (s *Server) Space() *espacio.Service { return s.space }

// Conversation es el servicio de conversación; la cola elimina con él lo borrado.
func (s *Server) Conversation() *conv.Service { return s.conv }

// New arma el servidor y registra la organización de esta instalación.
func New(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, jd *jigd.Client) (*Server, error) {
	q := store.New(db.Joined{Pool: pool})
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
			"sin eso todos los que entran por él comparten los frenos por dirección")
	}
	authz.WatchDiskFile(cfg.DiskFullFile)
	if cfg.ProjectCreation == "admin" {
		authz.RestrictCode(q)
	} else {
		authz.RestrictCode(nil)
	}
	az := authz.New(q)
	acc := accounts.New(pool, az)
	acc.OpenOrgCreation = cfg.OpenOrgs
	if cfg.Mode == config.ModeCloud { // sin planes no hay topes que multiplicar
		acc.FreeOrgs = cfg.FreeOrgsPerPerson
	}
	acc.Sink = jigdVisibility{jd: jd}
	qs := quota.New(pool, cfg.Mode == config.ModeCloud)
	qs.StorageBaseMB = cfg.OwnerStorageMB
	qs.MergedFreeMB = cfg.MergedFreeMB
	space := espacio.New(pool, jd, qs)
	space.BaseURL = cfg.BaseURL
	space.Total = cfg.StorageTotalMB << 20
	// Un aviso de «no queda sitio» solo nombra los proyectos que quien lo lee puede ver.
	space.CanRead = func(ctx context.Context, user uuid.UUID, p store.Project) bool {
		u, err := q.GetUser(ctx, user)
		return err == nil && az.Can(rls.WithOrg(ctx, p.OrgID), authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p))
	}
	acc.Quota = qs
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
	master, err := secretbox.LoadMasterKey(cfg.SecretKey, cfg.DataDir)
	if err != nil {
		return nil, err
	}
	// Las imágenes externas de README, notas y comentarios pasan por jighub (la CSP no se abre a la red).
	img := imgproxy.New(master, false)
	img.PerHostPerMinute = cfg.ImagesPerHostPerMinute
	img.SetOrigin(cfg.BaseURL)
	designKey := newDesignKey(master)
	md.SetImageProxy(img.URL)
	keys, err := tokens.NewKeyring(ctx, q, master)
	if err != nil {
		return nil, err
	}
	exch := tokens.NewExchanger(tk, keys, az, q, cfg.BaseURL, cfg.JigdAudiences)
	exch.RequireDPoP = cfg.RequireDPoP
	exch.ProjectCreation = func(a authz.Actor) bool { return cfg.Mode == config.ModeSingle || a.Admin }
	exch.Allow = newLimiter(60, time.Minute).named(obs.LimiterToken).allow
	oa := oauthsrv.New(pool, az, cfg.BaseURL)
	oa.Allow = newLimiter(60, time.Minute).named(obs.LimiterToken).allow
	oa.DynamicForced = cfg.OAuthDynamic
	rn := runners.New(pool, az, jd)
	acc.RunnerRevoked = func(ctx context.Context, id uuid.UUID, reason string) { rn.Notify(ctx, id, reason) }
	oa.Devices, oa.Runners = exch, rn
	tk.OAuth = oa
	u, _ := url.Parse(cfg.BaseURL)
	s := &Server{
		cfg: cfg, pool: pool, q: q, auth: a, authz: az, accounts: acc, space: space, tokens: tk, keys: keys, exch: exch, oauth: oa, runners: rn, audit: audit.New(q), api: api.New(api.Deps{Q: q, Authz: az, Tokens: tk, BaseURL: cfg.BaseURL, Version: Version, Accounts: acc}), jd: jd, cache: newCache(512), org: org,
		limit: newLimiter(30, time.Minute).named(obs.LimiterCeremonias), origin: u.Scheme + "://" + u.Host,
		img: img, designKey: designKey, twofactor: twofactor.New(pool, master), codeLimit: newLimiter(10, 5*time.Minute).named(obs.LimiterCodigos),
	}
	if cfg.AnonReportsPerHour > 0 {
		s.anonReports = newLimiter(cfg.AnonReportsPerHour, time.Hour).named(obs.LimiterReportes)
	}
	acc.Sink = jigdVisibility{jd: jd, forget: s.forgetJig}
	acc.OnDoubt = s.notifyDoubt
	exch.JigdProjects = s.jigProjects // lo que dijo la última comparación: canjear no llama a jig
	s.descargas.maxTotal, s.descargas.maxBytes = cfg.MaxDownloads, cfg.DownloadMaxMB<<20
	// Planes, cuotas y facturación (modo cloud): se enganchan aquí para no tocar la línea de arriba.
	s.quota, s.billing = qs, billing.New(pool, az, prov, qs)
	s.api.SetQuota(qs)
	s.api.SetOrgAgentsLimit(cfg.OrgAgentsPerMinute)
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
	s.conv = conv.New(pool, q)
	if cfg.Purge == config.PurgeDelete {
		if err := s.conv.EnablePurge(ctx); err != nil {
			slog.ErrorContext(ctx, "JIGHUB_PURGA=borrar sin la protección de lo que borró la moderación: se queda en contar", "error", err)
		}
	}
	md.SetOrigin(cfg.BaseURL)
	s.com = community.New(pool, q)
	s.conv.Meter = s.textLimit()
	s.com.Meter = s.conv.Meter
	s.limitNotices()
	// Los alcances que jig recibe son otra puerta de escritura: un agente de una organización privada no escribe fuera de ella.
	exch.Outside = func(ctx context.Context, actor authz.Actor, org uuid.UUID) bool {
		u, err := q.GetUser(ctx, actor.ID)
		return err != nil || s.com.AgentReach(ctx, u, org) != nil
	}
	s.com.Quota, s.com.Space, s.com.Daily = qs, space, daily
	oa.Space = space
	s.sp = sponsors.New(pool, q)
	s.conv.Register(discussionKind())
	s.labels = labels.New(q, s.conv)
	s.reviews = review.New(q, s.conv)
	if jd != nil {
		s.reviews.Jig, s.reviews.BaseURL = jd, cfg.BaseURL // cada revisión deja en la ficha del @N quién, el resultado y el enlace
	}
	s.wireWebhooks(master)
	s.wireSSO(master)
	s.wireCI()
	s.wirePropuestas()
	s.wireChecks()
	s.hookReleases()
	s.wireIssues()
	s.api.SetTools(api.Tools{JD: jd, Conv: s.conv, Labels: s.labels, Reviews: s.reviews, Webhooks: s.hooks, OnApproval: s.approvalDecided, OnRevert: s.forgetReverted})
	s.routes()
	return s, nil
}

// Handler devuelve el manejador raíz con sus capas de seguridad y registro.
func (s *Server) Handler() http.Handler {
	return obs.WithRequestIDMiddleware(s.clientAddr(s.logging(compress(htmxOnlyPages(keepTyped(s.security(s.recoverer(s.dbGuard(s.withSession(s.guard(s.ssoScoped(s.scope(s.withActor(s.sameOrigin(s.diskGate(s.termsGate(s.uploadGate(s.withPhotos(s.withClosing(http.HandlerFunc(s.dispatch)))))))))))))))))))))
}

// reserved son los primeros segmentos de ruta que no son una organización.
var reserved = map[string]bool{
	"tableros":  true, // /tableros lleva a los tableros de planificación de tu organización (tableros.go)
	"actividad": true,
	"insignias": true,
	"":          true, "static": true, "assets": true, "entrar": true, "registro": true, "recuperar": true, "salir": true,
	"salud": true, "listo": true, "metrics": true, "proyectos": true, "para-mirar": true, "avisos": true, "ajustes": true, "api": true, "favicon.ico": true, "robots.txt": true, "sitemap.xml": true, "sitemap": true, "tarjeta.png": true,
	"orgs": true, "oauth": true, "dispositivo": true, ".well-known": true, "invitacion": true, "mcp": true,
	"avatar": true, "scim": true, "nuevo": true, "importar": true, "importaciones": true, "colecciones": true, "para-empezar": true, "buscar": true, "u": true, "moderacion": true, "admin": true, "issues": true,
	"migrar": true, "migraciones": true, "img": true, "enlace": true, "sso": true, "hooks": true, "paleta": true,
	"v1": true, // con jigd abierto, el proxy manda /v1/ a jigd
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	seg := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)[0]
	if reserved[seg] {
		if s.unknownPage(r) { // una dirección mal escrita en un navegador no acaba en el «404 page not found» de Go
			s.notFound(w, r)
			return
		}
		s.global.ServeHTTP(w, r)
		return
	}
	if s.boards.owns(r) { // /{org}/tableros...: los tableros de planificación tienen su propio mux (tableros.go)
		s.boards.mux.ServeHTTP(w, r)
		return
	}
	s.projects.ServeHTTP(w, r)
}

// unknownPage dice si es un navegador pidiendo una página que no existe; la API y los clientes reciben la respuesta corta.
func (s *Server) unknownPage(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	if _, pattern := s.global.Handler(r); pattern != "" {
		return false
	}
	asPost := r.Clone(r.Context()) // una ruta que solo admite POST sigue respondiendo 405
	asPost.Method = http.MethodPost
	_, pattern := s.global.Handler(asPost)
	return pattern == ""
}

func (s *Server) routes() {
	g := http.NewServeMux()
	g.Handle("GET /static/", http.StripPrefix("/static/", s.staticHandler()))
	g.HandleFunc("GET "+diagramFramePath, s.diagramFrame) // marco.go
	g.HandleFunc("GET /{$}", s.home)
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
	g.Handle("/api/", s.oauth.WithResourceMetadata(s.api))
	g.HandleFunc("GET /api/{$}", s.apiDocs)
	g.Handle("/mcp", s.mcpHandler())
	g.Handle("POST /oauth/token", s.oauth.TokenRoute(http.HandlerFunc(s.exch.HandleToken)))
	g.HandleFunc("GET /.well-known/jwks.json", s.exch.HandleJWKS)
	g.Handle("GET /.well-known/oauth-authorization-server", s.oauth.MergeMetadata(http.HandlerFunc(s.exch.HandleMetadata)))
	s.registerSeguridad(g)
	g.HandleFunc("GET /proyectos", s.needUser(s.resumeReturn(s.projectList)))
	g.HandleFunc("GET /proyectos/conmutador", s.projectSwitcher)
	g.HandleFunc("GET /proyectos/sin-acceso", s.accessLost)
	g.HandleFunc("GET /para-mirar/contadores", s.needUser(s.inboxCounter))
	g.HandleFunc("GET /issues", s.issuesGlobal)
	g.HandleFunc("GET /paleta", s.paletteJSON)
	s.routesVivoGlobal(g)
	s.routesWebhooksOrg(g)
	g.HandleFunc("GET /avisos", s.needUser(s.noticesPage))
	g.HandleFunc("POST /avisos/leidos", s.needUser(s.noticesRead))
	s.global = g

	p := http.NewServeMux()
	p.HandleFunc("GET /{org}/{proj}/{$}", s.project(s.homePage))
	p.HandleFunc("GET /{org}/{proj}/arbol/{path...}", s.project(s.codeDir))
	p.HandleFunc("GET /{org}/{proj}/archivo/{path...}", s.project(s.codeFile))
	p.HandleFunc("GET /{org}/{proj}/arbol-lateral/{path...}", s.project(s.arbolLateral))
	p.HandleFunc("GET /{org}/{proj}/crudo/{path...}", s.project(s.codeRaw))
	p.HandleFunc("GET /{org}/{proj}/descargar/{file}", s.projectBearer(s.codeDownload)) // aparta su memoria dentro, tras tomar puesto
	p.HandleFunc("GET /{org}/{proj}/historia/{path...}", s.project(s.codeHistory))
	p.HandleFunc("GET /{org}/{proj}/historia", s.project(s.codeHistory))
	p.HandleFunc("GET /{org}/{proj}/comparar/{range}", s.heavy(fixed(compareMemory), s.project(s.codeCompare)))
	p.HandleFunc("GET /{org}/{proj}/comparar", s.project(s.compareGo))
	p.HandleFunc("GET /{org}/{proj}/diff-rango/{range}", s.heavy(fixed(compareMemory), s.project(s.codeCompareJSON)))
	p.HandleFunc("GET /{org}/{proj}/ir", s.project(s.goRef))
	p.HandleFunc("GET /{org}/{proj}/buscar", s.searchGate(s.project(s.searchPage)))
	p.HandleFunc("GET /{org}/{proj}/contadores", s.project(s.projectCounters))
	p.HandleFunc("GET /{org}/{proj}/acerca/lenguajes", s.project(s.acercaLenguajes))
	p.HandleFunc("GET /{org}/{proj}/tronco", s.project(s.trunk))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}", s.project(s.changeSummary))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/archivos", s.project(s.changeFiles))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/diff.json", s.project(s.changeDiffJSON))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/motivo.json", s.project(s.changeLineMotive))
	p.HandleFunc("GET /{org}/{proj}/diff-rango/{range}/motivo.json", s.project(s.compareLineMotive))
	p.HandleFunc("GET /{org}/{proj}/estado", s.project(s.statusFragment))
	p.HandleFunc("GET /{org}/{proj}/acceso", s.projectAccess)
	s.routesVivoProject(p)
	s.routesIssues(p)
	s.routesWebhooksProject(p)
	// Conversación, etiquetas y revisión (conversation.go, labels_page.go).
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/revision", s.project(s.changeReview))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/pruebas", s.project(s.changeTests))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/comentarios.json", s.project(s.changeComments))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/vivo", s.project(s.changeLive))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/vistos.json", s.project(s.changeViewed))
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
	p.HandleFunc("POST /{org}/{proj}/vista-previa", s.project(s.writer(authz.ProjectComment, s.mdPreview)))
	p.HandleFunc("GET /{org}/{proj}/etiquetas", s.project(s.labelsPage))
	p.HandleFunc("POST /{org}/{proj}/etiquetas", s.project(s.writer(authz.ProjectSettings, s.labelCreate)))
	p.HandleFunc("POST /{org}/{proj}/etiquetas/{id}/editar", s.project(s.writer(authz.ProjectSettings, s.labelEdit)))
	p.HandleFunc("POST /{org}/{proj}/etiquetas/{id}/borrar", s.project(s.writer(authz.ProjectSettings, s.labelDelete)))
	s.routesSimbolos(p)
	s.registerEdicion(p)
	s.registerBorrado(p)
	s.registerGestion(p)
	s.registerSubida(p)
	s.registerRevertir(p)
	p.HandleFunc("GET /{org}/{proj}/{rest...}", s.notFound)
	s.registerPropuestas(p)
	s.registerCuentas(g, p)
	s.registerComunidad(g, p)
	s.registerSEO(g, p) // robots, sitemap, tarjetas sociales e insignia (seo.go, tarjeta.go)
	s.registerProyectosNuevos(g, p)
	s.registerEspejo(p)
	s.registerPortadas(p)
	s.registerMigrar(g)
	g.HandleFunc("POST "+mirrorHookPrefix+"{id}", s.mirrorHook)
	s.projects = p
}

// --- capas ---

type ctxKey int

const (
	keyUser ctxKey = iota
	keyNonce
	keyTema
)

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
		ctx := templ.WithNonce(context.WithValue(r.Context(), keyNonce, nonce), nonce)
		ctx = withJigAccess(ctx, s.jigAccess())
		if s.cfg.DiffColor {
			ctx = ui.ConColorDeDiff(ctx)
		}
		ctx = withSelfService(ctx, s.selfServiceHelp())
		if c, err := r.Cookie("jighub_tema"); err == nil && (c.Value == "claro" || c.Value == "oscuro") {
			ctx = context.WithValue(ctx, keyTema, c.Value)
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
		cookie := !strings.HasPrefix(p, "/api/") && p != "/mcp" && !strings.HasPrefix(p, "/scim/") && !oauthMachinePath(p)
		seen := r.WithContext(context.WithoutCancel(r.Context()))
		next.ServeHTTP(w, r.WithContext(authz.WithActor(tope.WithOrigin(r.Context(), clientIP(r)), func() authz.Actor {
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
			// El webhook del espejo lo llama un servidor de git, sin cookie: lo autentica la firma (espejo.go).
			if strings.HasPrefix(r.URL.Path, mirrorHookPrefix) {
				break
			}
			// La baja del correo se aplica sin sesión ni cookie (un clic desde el cliente de correo): la autoriza el token firmado.
			if r.URL.Path == notify.UnsubscribePath {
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
					setNotice(w, r, originNotice)
					http.Error(w, "origen no permitido", http.StatusForbidden)
					return
				}
			} else if o != s.origin {
				setNotice(w, r, originNotice)
				http.Error(w, "origen no permitido", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	code   int
	stream bool // la respuesta es un flujo SSE: su duración es la de la conexión, no la de una petición lenta
}

func (w *statusWriter) markStream() {
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") {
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
				s.fail(w, r, http.StatusInternalServerError, "Algo se rompió de nuestro lado", "Pánico en la ruta. La pila está en el registro del servidor, con el mismo identificador.")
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
		return store.User{}, false
	}
	s.auth.Touch(r.Context(), c.Value, clientIP(r)) // «activa hace…» de Ajustes → Sesiones; escribe como mucho una vez por minuto
	return u, true
}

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
			}
			s.toLogin(w, r)
			return
		}
		h(w, r, u)
	}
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
	s.ssoOutsideNotice(w, r)
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
}

// project resuelve {org}/{proj}, comprueba que se pueda ver y entrega el proyecto con el usuario (si lo hay).
func (s *Server) project(h func(http.ResponseWriter, *http.Request, ProjectRef, *store.User)) http.HandlerFunc {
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
		// Política «exigir 2FA o passkey» de la organización (dospasos.go). Va antes de buscar el proyecto: a un miembro frenado
		// le responde igual exista o no.
		if s.strongAuthWall(w, r, org, actorOf(up)) {
			return
		}
		p, err := s.q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("proj")})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { // un fallo de la base no es «esa página no existe»
			slog.Error("no se pudo leer el proyecto", "ruta", r.URL.Path, "error", err)
			s.fail(w, r, http.StatusServiceUnavailable, "No pudimos abrir el proyecto", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
			return
		}
		if err != nil || !s.canView(r.Context(), p, up) {
			s.notFound(w, r) // lo privado responde como lo que no existe, con sesión y sin ella
			return
		}
		if p.JigdDoubtMs != nil && r.URL.Path != "/"+r.PathValue("org")+"/"+r.PathValue("proj")+"/enlace" { // en duda (solo llegan sus dueños): primero se decide
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r, ProjectRef{Org: org, Project: p}.Base()+"/enlace", http.StatusSeeOther)
				return
			}
			s.fail(w, r, http.StatusConflict, "Falta decidir qué proyecto es", "En jig se volvió a crear con el mismo nombre. Di primero si es el mismo o es otro.")
			return
		}
		if p.JigdDoubtMs != nil {
			h(w, r, ProjectRef{Org: org, Project: p}, up)
			return
		}
		if p.ArchivedAt.Valid && archivedRefuses(r) {
			s.fail(w, r, http.StatusForbidden, "Este proyecto está archivado", "Un proyecto archivado es de solo lectura. Quien es dueño puede reabrirlo en Ajustes → Avanzado.")
			return
		}
		r = s.withProjectModBadge(r, p, up) // contador de reportes y apelaciones en el menú de quien modera (moderacion_sanciones.go)
		r = s.withNav(r, p)                 // cifras de las pestañas (navegacion.go)
		r = s.withReadable(r, up)           // qué otros proyectos lee quien mira, para enlazar `otro#12` solo si puede (issues_entre_proyectos.go)
		ref := ProjectRef{Org: org, Project: p}
		if p.Visibility != authz.VisPublic {
			w = &sinGuardar{ResponseWriter: w}
		}
		h(w, r.WithContext(context.WithValue(r.Context(), claveProyecto{}, ref)), ref, up) // de qué carriles se habla (responsables.go)
	}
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
		all := rls.Maintenance(ctx, "sincronizar con jigd: no duplicar lo de ninguna organización, hecho o a medias")
		reserved, err := s.q.ListReservedJigdNames(all)
		if err != nil {
			return struct{}{}, err
		}
		importing, err := s.q.ListImportingJigdNames(all)
		if err != nil {
			return struct{}{}, err
		}
		// Lo ya registrado, en cualquier organización: una segunda fila privada aquí impediría abrirlo en jig.
		projects, err := s.q.ListAllProjects(all)
		if err != nil {
			return struct{}{}, err
		}
		for _, n := range append(reserved, importing...) {
			skip[n] = true
		}
		for _, p := range projects {
			skip[p.JigdProject] = true
			if p.OrgID == s.org.ID { // una fila desligada conserva su nombre corto: el proyecto nuevo de jig no cabe con él
				skip[p.Slug] = true
			}
		}
		for _, n := range list.Projects {
			if skip[n] {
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
	// Antes de atender: en la nube no queda ningún plan de pago conseguido sin pagar.
	if _, err := s.billing.RevokeUnpaid(ctx); err != nil {
		slog.Error("no se pudieron retirar los planes de pago sin cobro", "error", err)
	}
}

// refreshBudget es lo más que una página espera a que el índice del tronco se ponga al día.
const refreshBudget = 6 * time.Second

func (s *Server) refresh(ctx context.Context, p store.Project) error {
	_, err := memo(s.cache, "refresh:"+jigKey(p), 2*time.Second, func() (struct{}, error) {
		// Una historia de cien mil cambios sin indexar no cabe en una página: aquí se avanza un rato y el resto lo sigue la cola.
		cctx, cancel := context.WithTimeout(ctx, refreshBudget)
		defer cancel()
		_, _, err := index.Refresh(cctx, s.q, s.jd, p)
		return struct{}{}, err
	})
	return err
}

// --- respuestas ---

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if w.Header().Get("Cache-Control") == "" { // las respuestas con secretos ya pusieron no-store
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	r = s.withBadge(r)
	r = s.withLoginAlerts(r)
	r = s.conResponsables(r)
	// Se pinta entero antes de responder: si una plantilla entra en pánico, sale la página de error y no media página con un 200.
	var page bytes.Buffer
	if err := c.Render(r.Context(), &page); err != nil {
		slog.ErrorContext(r.Context(), "render", "ruta", r.URL.Path, "error", err)
	}
	w.WriteHeader(status)
	_, _ = w.Write(page.Bytes())
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// notFound es la misma página para lo que no existe y para lo que no se puede ver. Sin sesión ofrece entrar y volver a la
// misma dirección (volver.go).
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	const detail = "La dirección no existe o no tienes acceso. "
	vm := s.errorVM(r, http.StatusNotFound, "No encontramos esa página", detail+"Revisa que esté bien escrita.", "")
	if vm.User == nil && htmxWrite(r) { // en un proyecto privado, sin sesión el envío acaba aquí
		s.toLogin(w, r)
		return
	}
	if vm.User == nil {
		vm.Detail = detail + "Entra para verlo: si tienes acceso, te llevamos a esta misma página."
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			vm.Back = r.URL.RequestURI()
		}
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
	return map[string]int{"Forbidden": http.StatusForbidden, "Busy": http.StatusServiceUnavailable, "Conflict": http.StatusConflict,
		"Closed": http.StatusConflict, "QuotaExceeded": http.StatusRequestEntityTooLarge}[je.Code]
}

// jigdFail traduce un error de jigd a una página que dice el problema y la salida.
func (s *Server) jigdFail(w http.ResponseWriter, r *http.Request, err error) {
	var mem *tope.MemoryError
	switch {
	case errors.As(err, &mem): // no es de jig: no hubo sitio en la memoria para este trabajo (tope.Heavy)
		mem.SetHeader(w.Header())
		s.fail(w, r, mem.Status(), "No se hizo", mem.UserMessage())
	case jigd.IsNotFound(err):
		slog.Warn("jig no encontró el dato", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusNotFound, "No encontramos eso en el proyecto", "Puede que se haya borrado o que el enlace esté mal escrito.")
	case jigd.MaybeDone(err): // una escritura sin respuesta: no se afirma que no se hizo
		slog.ErrorContext(r.Context(), "jigd no contestó a una escritura", "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No sabemos si se hizo", jigd.Plain(err))
	case errors.Is(err, jigd.ErrUnavailable):
		slog.ErrorContext(r.Context(), "jigd no responde", "error", err)
		detail := "jighub no puede leer el proyecto en este momento. Si sigue así unos minutos, avisa a quien administra esta instalación."
		reads := r.Method == http.MethodGet || r.Method == http.MethodHead
		if reads {
			detail = "jighub no puede leer el proyecto en este momento. La página se vuelve a cargar sola; si sigue así unos minutos, avisa a quien administra esta instalación."
		}
		var operator string
		if s.jigFolders() {
			operator = "Comprueba que jigd esté corriendo (pgrep -fl jigd) y que JIGHUB_JIGD_SOCKET apunte a su socket. " + err.Error()
		}
		vm := s.errorVM(r, http.StatusServiceUnavailable, "El proyecto no responde ahora", detail, operator)
		vm.Retry = reads
		s.renderError(w, r, vm)
	case errors.Is(err, pgx.ErrNoRows):
		s.notFound(w, r)
	case isLimited(err): // jig rechaza por el tope y los reintentos no bastaron
		after, _ := jigd.Limited(err)
		if after > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(after.Seconds())))
		}
		s.fail(w, r, http.StatusServiceUnavailable, "Hay demasiada gente pidiendo a la vez", jigd.Plain(err))
	case refusedStatus(err) != 0: // jig contestó que no a lo que se pidió: se dice qué pasó, no es un fallo nuestro
		s.fail(w, r, refusedStatus(err), "No se hizo", jigd.Plain(err))
	default:
		slog.Error("error al leer de jigd", "ruta", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusBadGateway, "No pudimos leer el proyecto", err.Error())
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
		out["db"] = "caída"
		code = http.StatusServiceUnavailable
	} else {
		out["db"] = "ok"
	}
	if err := s.jd.Call(ctx, "ping", nil, nil); err != nil {
		out["jigd"] = "caído"
		code = http.StatusServiceUnavailable
	} else {
		out["jigd"] = "ok"
	}
	if s.queueUp != nil { // solo informa: el supervisor se encarga de reiniciar la cola, no hace falta que el contenedor se reinicie por ella
		out["cola"] = map[bool]string{true: "ok", false: "caída"}[s.queueUp()]
	}
	s.writeJSON(w, code, out)
}
