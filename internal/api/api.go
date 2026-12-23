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
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/apiusage"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/congelacion"
	"jighub/internal/estadisticas"
	"jighub/internal/fragmentos"
	"jighub/internal/oauthsrv"
	"jighub/internal/obs"
	"jighub/internal/onboarding"
	"jighub/internal/purgados"
	"jighub/internal/quota"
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
	// Version sale en info.version de la especificación OpenAPI.
	Version       string
	AnonPerMinute int
	// Accounts hace las mutaciones de proyectos (cuentas.go): crear y cambiar nombre y descripción. nil: esas rutas contestan 503.
	Accounts *accounts.Service
	// Apps es el directorio de aplicaciones (aplicaciones.go). nil: esas rutas contestan 503.
	Apps *oauthsrv.Service
}

// API es el manejador de /api/v1.
type API struct {
	d    Deps
	au   *audit.Recorder
	mux  *http.ServeMux
	iss  IssueTools    // issues.go
	prop ProposalTools // propuestas.go
	rel  ReleaseTools  // versiones.go
	// agentLimits son los topes por agente (topes_agente.go).
	agentLimits *topesagente.Service
	pkg         PackageTools    // Paquetes (paquetes.go)
	checks      CheckTools      // checks.go
	dep         DeploymentTools // despliegues.go
	leaks       *claves.Service // claves.go
	com         CommunityTools  // comunidad.go: bloqueos, interruptor y límites en las escrituras
	wiki        *wiki.Service   // wiki.go
	purged      *purgados.List  // avisos.go
	t           Tools           // tools.go
	sites       SiteTools       // sitios.go: solo con dominio de sitios
	files       IssueFileTools  // issues_archivo.go
	images      IssueImageTools // issues_imagenes.go: solo con JIGHUB_ISSUE_IMAGES
	// figures recuerda un minuto las estadísticas calculadas (estadisticas.go).
	figures estadisticas.Guardadas
	// plantillas_proyecto.go; nil: esas rutas contestan 503.
	onb *onboarding.Service
	// fragmentos.go; nil: esas rutas contestan 503.
	snippets         *fragmentos.Service
	snippetCommented func(context.Context, fragmentos.Fragment, fragmentos.Comment)
	lim              *limiter
	// commits.go: ritmo de `POST …/commits` y envíos ya atendidos por `Idempotency-Key`.
	commitLim   *limiter
	usage       *apiusage.Recorder // uso.go; nil: no se cuenta
	commitKeys  commitKeys
	analysisLim *limiter // envíos de informes por proyecto (analisis.go)
	routes      []string

	// orgPerMinute es el tope por organización del modo cloud (limite_org.go).
	orgPerMinute int
	// orgAgentsPerMinute es el cupo común de los agentes de cada organización (limite_ritmo.go).
	orgAgentsPerMinute int

	gate entryGate // horarios.go: nil, sin frenos

	freeze *congelacion.Service // congelacion.go: nil, sin ventanas

	specMu sync.Mutex
	spec   *Spec // la especificación resuelta; se descarta si se registra otra ruta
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
	if d.AnonPerMinute <= 0 {
		d.AnonPerMinute = defaultAnonPerMinute
	}
	a := &API{d: d, au: audit.New(d.Q), mux: http.NewServeMux(), lim: newLimiter(time.Minute), orgAgentsPerMinute: d.TokenPerMinute}
	a.handle("GET /api/v1/user", a.need(a.user))
	a.handle("GET /api/v1/orgs", a.need(a.orgs))
	a.handle("GET /api/v1/orgs/{org}", a.need(a.org))
	a.handle("GET /api/v1/orgs/{org}/members", a.need(a.members))
	a.handle("GET /api/v1/orgs/{org}/outside-collaborators", a.need(a.outsideCollaborators))
	a.handle("GET /api/v1/orgs/{org}/projects", a.any(a.orgProjects))
	a.handle("GET /api/v1/projects", a.any(a.projects))
	a.handle("GET /api/v1/projects/{org}/{project}", a.any(a.project))
	a.registerAccounts()
	a.registerHours()
	a.registerRules()
	a.registerNewProjects() // ajustes_proyectos_nuevos.go
	a.registerProperties()
	a.registerSettingsCopy()
	a.registerAutolinks()
	a.registerAuthorship()
	a.registerStats()
	a.registerTraffic()
	a.registerCodeSearch()
	a.registerSymbolUses()
	a.registerChangeSearch()
	a.registerTicketSearch()
	a.registerSavedReplies()
	a.registerFragments()
	a.registerCommunity()
	a.registerApps()
	a.registerProjectTemplates()
	a.registerPushMirror()
	a.registerFreeze()
	a.registerToday()
	a.registerAgentLimits() // topes_agente.go
	a.registerUsage()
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
		fail(w, http.StatusMethodNotAllowed, "method_not_allowed", "Ese método no existe en esta ruta.")
		return
	}
	fail(w, http.StatusNotFound, "not_found", "Esa ruta de la API no existe.")
}

// ServeHTTP implementa http.Handler. Toda respuesta lleva X-Request-Id; las lecturas llevan ETag y Cache-Control (core.go).
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Vary", "Authorization")
	h.Set("X-Request-Id", newRequestID())
	bw := &bufWriter{w: w, h: h}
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

// authedKey guarda en la petición a quien ya se identificó.
type authedKey struct{}

// authenticate lee el token de la cabecera. Sin cabecera, anónimo; con cabecera mala, 401 (nunca se «degrada» a
// anónimo: quien manda un token roto debe enterarse).
func (a *API) authenticate(w http.ResponseWriter, r *http.Request) (caller, bool) {
	// followMoved ya la identificó y le descontó el ritmo.
	if c, done := r.Context().Value(authedKey{}).(caller); done {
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
		if err != nil {
			if errors.Is(err, tokens.ErrInvalidToken) {
				// Quien prueba tokens al azar tiene el ritmo de un anónimo, y pasado el tope ya no llena la auditoría.
				if retry, allowed := a.BadToken(c.ip); !allowed {
					obs.CountRateLimited(obs.LimiterAPI)
					tope.SetRetryAfter(w.Header(), retry)
					fail(w, http.StatusTooManyRequests, "rate_limited", fmt.Sprintf("Demasiados tokens no válidos desde tu dirección (el máximo es %d por minuto); espera %s.", a.d.AnonPerMinute, tope.Wait(retry)))
					return c, false
				}
				a.au.Log(r.Context(), audit.Event{Action: audit.TokenRejected, ResourceKind: "api", Result: audit.Denied, IP: c.ip, Detail: map[string]any{"ruta": r.URL.Path}})
				w.Header().Set("WWW-Authenticate", `Bearer realm="jighub", error="invalid_token"`)
				fail(w, http.StatusUnauthorized, "invalid_token", "El token no es válido, venció o se revocó.")
			} else {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo validar el token.")
			}
			return c, false
		}
		c.actor, c.token = pr.Actor, &pr
		c.payer, c.payerOrg = a.payer(r.Context(), pr)
	}
	if internal {
		return c, a.orgBudget(w, r, c)
	}
	var got rate
	if c.token != nil {
		got = a.spend(*c.token, c.payer, c.payerOrg)
	} else {
		got = a.count(tope.OriginKey(c.ip), a.d.AnonPerMinute, "Pasaste el límite de %d peticiones por minuto sin token desde tu dirección. Con un token el límite es mayor.")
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
		fail(w, http.StatusTooManyRequests, "rate_limited", got.over+" Espera "+wait+" s.")
		return c, false
	}
	return c, a.orgBudget(w, r, c)
}

type handler func(w http.ResponseWriter, r *http.Request, c caller)

// any acepta anónimos (proyectos públicos); need exige un token.
func (a *API) any(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if c, ok := a.authenticate(w, r); ok && a.ssoAllows(w, r, c, true) && a.sectionOpen(w, r, c) {
			h(w, c.signed(r), c)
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
			fail(w, http.StatusUnauthorized, "unauthorized", "Esta ruta necesita un token.")
			return
		}
		if !a.ssoAllows(w, r, c, false) || !a.reaches(w, r, c) || !a.writable(w, r, c) || !a.sectionOpen(w, r, c) {
			return
		}
		h(w, c.signed(r), c)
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
	if !off || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return true
	}
	fail(w, http.StatusNotFound, "section_off", "Este proyecto tiene apagada la sección "+sec.Name()+".")
	return false
}

// signed deja en el contexto quién hace la petición, con los límites de su token: con eso decide el emisor de tokens hacia jigd.
func (c caller) signed(r *http.Request) *http.Request {
	ctx := authz.WithActor(r.Context(), func() authz.Actor { return c.actor })
	if c.token != nil {
		ctx = tope.ChargeTo(ctx, c.payer)
	}
	return r.WithContext(ctx)
}

func (a *API) deny(w http.ResponseWriter, r *http.Request, c caller, act authz.Action, kind, id string) {
	a.au.Log(r.Context(), audit.Event{Action: audit.AccessDenied, ResourceKind: kind, ResourceID: id, Result: audit.Denied, IP: c.ip,
		Detail: map[string]any{"acción": string(act), "origen": "api"}}.By(c.actor))
	fail(w, http.StatusForbidden, "forbidden", "El token no permite esto.")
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
}

type respJSON struct {
	Kind   string `json:"kind"` // user | org
	ID     string `json:"id"`
	Handle string `json:"handle,omitempty"`
}

type tokenJSON struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Permissions []string  `json:"permissions"`
	ProjectIDs  []string  `json:"project_ids,omitempty"` // vacío: todos los proyectos del titular
	ExpiresAt   time.Time `json:"expires_at"`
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
}

type projectJSON struct {
	ID          string `json:"id"`
	Org         string `json:"org"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	// ClosingInJig: ya no es público en jighub y jig aún no lo ha confirmado: allí puede seguir leyéndose.
	ClosingInJig bool     `json:"closing_in_jig,omitempty"`
	JigProject   string   `json:"jig_project"`
	URL          string   `json:"url"`
	Role         string   `json:"role,omitempty"`
	Can          []string `json:"can,omitempty"`
	// Sections: qué secciones opcionales están encendidas (solo en el detalle de un proyecto).
	Sections *sectionsJSON `json:"sections,omitempty"`
}

type sectionsJSON struct {
	Issues      bool `json:"issues"`
	Wiki        bool `json:"wiki"`
	Discussions bool `json:"discussions"`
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
	j := projectJSON{ID: p.ID.String(), Org: org.Slug, Slug: p.Slug, Name: p.Name, Description: p.Description, Visibility: p.Visibility,
		JigProject: p.JigdProject, URL: strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug}
	if p.Visibility != authz.VisPublic {
		pending, err := a.d.Q.IsClosePending(ctx, p.JigdProject)
		j.ClosingInJig = pending || err != nil // sin poder comprobarlo no se da por cerrado
	}
	if detail {
		j.Sections = &sectionsJSON{Issues: !p.IssuesOff, Wiki: !p.WikiOff, Discussions: p.DiscussionsOn}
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
		tj := &tokenJSON{ID: t.ID.String(), Name: t.Name, Permissions: t.Permissions, ExpiresAt: t.ExpiresAt.Time}
		for _, id := range t.ProjectIds {
			tj.ProjectIDs = append(tj.ProjectIDs, id.String())
		}
		j.Token = tj
	}
	if orgs, err := a.d.Q.ListOrgsForUser(r.Context(), u.ID); err == nil {
		for _, o := range orgs {
			if a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(o.ID)) {
				j.Orgs = append(j.Orgs, orgRoleJSON{Slug: o.Slug, Role: o.Role})
			}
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
	for _, o := range rows {
		if a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(o.ID)) {
			out = append(out, orgJSON{ID: o.ID.String(), Slug: o.Slug, Name: o.Name, Role: o.Role, CreatedAt: o.CreatedAt.Time})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug }) // la base las da por nombre y el cursor es el slug
	if pg, good := paginate(w, r, out, func(o orgJSON) string { return o.Slug }, ascKey); good {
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
	rows, err := a.d.Q.ListOrgMembers(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los miembros.")
		return
	}
	out := []memberJSON{}
	for _, m := range rows {
		if m.DisabledAt.Valid {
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
	out := []projectJSON{}
	for _, p := range visible {
		if p.OrgID == org.ID {
			out = append(out, a.projectView(r.Context(), c, org, p, false))
		}
	}
	if len(out) == 0 && !a.d.Authz.Can(r.Context(), c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	if pg, good := paginate(w, r, out, func(p projectJSON) string { return p.Slug }, ascKey); good {
		ok(w, pg)
	}
}

// projects lista lo que se puede ver, de a una página leída de la base: el cursor es «organización/proyecto» del último.
func (a *API) projects(w http.ResponseWriter, r *http.Request, c caller) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	afterOrg, afterSlug, _ := strings.Cut(cursor, "/")
	rows, err := a.d.Authz.VisibleProjectsPage(r.Context(), c.actor, afterOrg, afterSlug, limit+1) // uno de más: dice si sigue
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	orgs := map[string]store.Organization{}
	pg := Page[projectJSON]{Data: []projectJSON{}}
	for i, p := range rows {
		if i == limit {
			last := pg.Data[len(pg.Data)-1]
			next := encodeCursor(last.Org + "/" + last.Slug)
			pg.NextCursor = &next
			setNextLink(w, r, next)
			break
		}
		org, found := orgs[p.OrgID.String()]
		if !found {
			if org, err = a.d.Q.GetOrg(r.Context(), p.OrgID); err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
				return
			}
			orgs[p.OrgID.String()] = org
		}
		pg.Data = append(pg.Data, a.projectView(r.Context(), c, org, p, false))
	}
	ok(w, pg)
}

func (a *API) project(w http.ResponseWriter, r *http.Request, c caller) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	if err != nil || !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return
	}
	ok(w, a.projectView(r.Context(), c, org, p, true))
}
