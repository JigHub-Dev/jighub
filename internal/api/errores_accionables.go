package api

// Los «no» más frecuentes, cada familia desde un solo sitio: qué falta y cómo conseguirlo (permiso), qué tope se pasó, cuánto
// queda y cuándo se repone (límites y cupos) y dónde mirar cuando algo no está. La API los escribe y /mcp y `jh` los repiten.
//
// Ninguno depende de lo que haya al otro lado: solo de quien llama y de la acción pedida. Un proyecto privado y uno que no
// existe contestan exactamente lo mismo.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/autoria"
	"jighub/internal/checks"
	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/parada"
	"jighub/internal/pathwatch"
	"jighub/internal/quota"
	"jighub/internal/relwatch"
	"jighub/internal/replies"
	"jighub/internal/searchwatch"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/terminalid"
	"jighub/internal/tokens"
	"jighub/internal/tope"
	"jighub/internal/webhooks"
)

const (
	msgNoProject = "No existe ese proyecto o no tienes acceso."
	msgNoOrg     = "No existe esa organización o no tienes acceso."
)

// ---- no está ----

// lookHint dice dónde mirar, según con qué entró quien llama. No puede depender del proyecto pedido.
func lookHint(c caller, org bool) string {
	list := "GET /api/v1/projects (en MCP, my_work; en jh, «jh proyectos») lista los que ves"
	if org {
		list = "GET /api/v1/orgs (en MCP, list_organizations; en jh, «jh organizaciones») lista las tuyas"
	}
	switch {
	case c.token == nil:
		return "Sin token solo se ve lo público: manda «Authorization: Bearer <token>»."
	case c.actor.Token.ListsProjects():
		return "Tu token solo llega a lo que se le marcó al crearlo; " + list + " y para lo demás hace falta un token que lo incluya."
	}
	hint := list + "; si debería estar, pide acceso a quien lo administra (o que lo renueve, si tenía fecha de caducidad)."
	if c.actor.Unmarked {
		hint += " " + authz.NeedsAdminMark
	}
	return hint
}

// hinted añade a un 404 de proyecto u organización dónde mirar. Está en el único sitio que escribe los errores para que
// todas las rutas que dicen «no está» sigan diciendo lo mismo entre sí.
func hinted(w http.ResponseWriter, msg string) string {
	b, ok := w.(*bufWriter)
	if !ok {
		return msg
	}
	switch {
	case msg == msgNoProject && b.noProjectHint != "":
		return msg + " " + b.noProjectHint
	case msg == msgNoOrg && b.noOrgHint != "":
		return msg + " " + b.noOrgHint
	}
	return msg
}

// remember deja en la respuesta las dos pistas de quien llama.
func remember(w http.ResponseWriter, c caller) {
	if b, ok := w.(*bufWriter); ok {
		b.noProjectHint, b.noOrgHint = lookHint(c, false), lookHint(c, true)
		b.agent = c.actor.Kind == "agent"
	}
}

// ---- permiso ----

// denial es `error.details` de un «no» por permiso.
type denial struct {
	Permission string `json:"permission"`     // el permiso de la acción pedida
	Reason     string `json:"reason"`         // token_permission | person_only | role | org_policy
	Role       string `json:"role,omitempty"` // el rol mínimo, si la acción lo pide
	How        string `json:"how,omitempty"`  // cómo conseguirlo
	// YourRole es tu rol en el proyecto; solo en el «no» de un proyecto que puedes leer.
	YourRole string `json:"your_role,omitempty"`
	// Ask es cómo dejarle la petición a quien responde; solo a un agente que ahí puede preguntar.
	Ask *askHow `json:"ask,omitempty"`
}

// howToGet dice cómo conseguir un token con el permiso, según quién llama.
func (a *API) howToGet(c caller, p authz.Action) string {
	web := strings.TrimRight(a.d.BaseURL, "/")
	switch {
	case !authz.TokenCanCarry(p):
		return "Ningún token lo lleva: lo hace una persona en la web."
	case authz.IsPersonalOnly(p):
		return "Solo lo lleva un token personal que su titular crea para sí en " + web + "/ajustes/tokens."
	case authz.IsTerminalOnly(p) && !authz.IsTokenMarked(p):
		return "Solo lo lleva la sesión de «jh»: la persona lo marca al aprobar «jh entrar»."
	case c.token != nil && c.token.App != uuid.Nil && a.isTerminalApp(context.Background(), c.token.App):
		return "Repite «" + terminalid.Nombre + " entrar " + web + "» y márcalo al aprobarlo."
	case c.token != nil && c.token.App != uuid.Nil:
		return "Vuelve a autorizar la aplicación y marca ese permiso."
	case c.actor.Kind == "agent":
		return "Un token no gana permisos después de creado: quien responde por ti crea otro con ese permiso en " + a.agentTokensAt(c) + " (pídeselo; " + askWay(c) + ")."
	}
	return "Un token no gana permisos después de creado: crea otro con ese permiso en " + web + "/ajustes/tokens (con «jh», «jh entrar» otra vez y márcalo)."
}

// askWay es cómo pide algo un agente. Preguntar en jighub pide el permiso de comentar: sin él, decirle que use ask_question lo
// devolvería al mismo «no».
func askWay(c caller) string {
	if !c.actor.Token.Carries(authz.ProjectComment) {
		return "en tu conversación, a quien te lanzó: este token no deja preguntar en jighub"
	}
	return "en MCP, ask_question; en jh, preguntar"
}

// agentTokensAt es la pantalla donde quien responde por el agente le crea un token: al agente de una organización se le
// crean en la organización, no en los ajustes de nadie.
func (a *API) agentTokensAt(c caller) string {
	web := strings.TrimRight(a.d.BaseURL, "/")
	if c.payerOrg {
		if o, err := a.d.Q.GetOrg(context.Background(), c.payer); err == nil {
			return web + "/orgs/" + o.Slug + "/agentes/" + c.actor.Handle
		}
	}
	return web + "/ajustes/agentes"
}

// boundedForOrg corrige el «no» por rol de algo de la organización entera cuando el rol basta y lo que sobra es que el
// token está limitado a algunos proyectos: pedir un rol que ya se tiene no lleva a ninguna parte.
func (a *API) boundedForOrg(r *http.Request, c caller, act authz.Action, msg string, d denial) (string, denial) {
	need := authz.NeedsOf(act)
	if d.Reason != "role" || !need.OfOrg && !need.OrgOwner || c.actor.Token == nil || !c.actor.Token.Carries(act) {
		return msg, d
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil || !c.actor.Token.ProjectBounded(org.ID) {
		return msg, d
	}
	if role, err := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); err != nil || !role.AtLeast(need.Role) {
		return msg, d
	}
	web := strings.TrimRight(a.d.BaseURL, "/")
	d.Reason = "token_scope"
	switch {
	case c.token != nil && c.token.App != uuid.Nil:
		d.How = "Vuelve a autorizar la aplicación sin limitarla a unos proyectos."
	case c.actor.Kind == "agent":
		d.How = "Quien responde por ti crea otro token con «Todos los proyectos a los que tiene acceso» en " + a.agentTokensAt(c) + "."
	default:
		d.How = "Crea otro token con «Todos los proyectos a los que tiene acceso» en " + web + "/ajustes/tokens."
	}
	perm := authz.TokenPermission(act)
	return "No alcanza para «" + authz.ActionLabel(perm) + "» (" + string(perm) + "): tu rol y el permiso del token bastan, pero el token está limitado a algunos proyectos y esto es de toda la organización. " + d.How, d
}

// denialOf explica por qué no se deja hacer act: que el token no lo lleva, que es cosa de una persona o que no basta el rol.
func (a *API) denialOf(c caller, act authz.Action) (string, denial) {
	perm := authz.TokenPermission(act)
	needs := authz.NeedsOf(act)
	name := "«" + authz.ActionLabel(perm) + "» (" + string(perm) + ")"
	d := denial{Permission: string(act), Role: string(needs.Role)}
	switch {
	case needs.HumanOnly && c.actor.Kind == "agent" && !authz.IsTokenMarked(perm):
		d.Reason, d.How = "person_only", "Pídeselo a la persona que responde por ti ("+askWay(c)+")."
		return name + " lo decide una persona: un agente no puede, tenga el permiso que tenga. " + d.How, d
	case !c.actor.Token.Carries(act):
		d.Reason, d.How = "token_permission", a.howToGet(c, perm)
		return "A tu token le falta el permiso " + name + ". " + d.How, d
	case needs.Role == authz.RoleNone:
		d.Reason = "role"
		msg := "Tu cuenta o el alcance de tu token no permiten " + name + " aquí."
		if c.actor.Kind == "agent" {
			msg += " Pídeselo a quien responde por ti (" + askWay(c) + ")."
		}
		return msg, d
	}
	d.Reason = "role"
	where, who := "en el proyecto", "quien es dueño del proyecto"
	if needs.OfOrg {
		where, who = "en la organización", "un dueño de la organización"
	}
	if needs.OrgOwner {
		where, who = "de dueño de la organización", "un dueño de la organización"
	}
	msg := "No alcanza para " + name + ": hace falta el rol «" + needs.Role.Label() + "» o más " + where
	if needs.OrgOwner {
		msg = "No alcanza para " + name + ": solo un dueño de la organización"
	}
	d.How = "El rol lo cambia " + who + "."
	msg += ". " + d.How
	if c.actor.Kind == "agent" {
		msg += " Un agente no pasa del rol de quien responde por él: pídeselo a esa persona (" + askWay(c) + ")."
	}
	if c.actor.Token.ListsProjects() {
		msg += " Tu token además está limitado a algunos proyectos (GET /api/v1/user los dice)."
	}
	return msg, d
}

// membersOnly es el 403 de lo que solo ven los miembros de un proyecto que quien llama sí puede leer: dice a quién pedir el rol.
func (a *API) membersOnly(w http.ResponseWriter, c caller, msg string) {
	how := "Pide un rol a quien administra el proyecto."
	if c.actor.Kind == "agent" {
		how = "Pídele a quien responde por ti que te dé un rol en el proyecto (en la web: Ajustes del proyecto → Quién puede → Acceso, con tu usuario «" + c.actor.Handle + "»)."
	}
	fail(w, http.StatusForbidden, "forbidden", msg+" "+how)
}

// askResponsible añade a un 403 que dice que algo es de personas a quién se lo pide un agente, si el texto no lo dice ya.
func askResponsible(w http.ResponseWriter, msg string) string {
	b, ok := w.(*bufWriter)
	if !ok || !b.agent || strings.Contains(msg, "respon") {
		return msg
	}
	if low := strings.ToLower(msg); !strings.Contains(low, "una persona") && !strings.Contains(low, "solo personas") {
		return msg
	}
	return strings.TrimSuffix(msg, ".") + ". Pídeselo a quien responde por ti (en MCP, ask_question; en jh, preguntar)."
}

// ---- pedirlo ----

// askHow es `error.details.ask`: cómo dejarle la petición a quien responde sin salir del flujo.
type askHow struct {
	URL   string `json:"url"`             // donde una persona la ve y la contesta
	Path  string `json:"path"`            // POST con {"question": …}
	MCP   string `json:"mcp"`             // la herramienta, con sus argumentos
	JH    string `json:"jh"`              // la orden
	Issue int    `json:"issue,omitempty"` // el issue de la acción, para adjuntarlo
}

// askDetails es `error.details` de lo que decide una persona cuando el «no» no es por permiso (denial) ni por cupo.
type askDetails struct {
	Reason string  `json:"reason"` // person_only
	Ask    *askHow `json:"ask"`
}

// askFor dice cómo preguntar desde la ruta de r, o nil. Pide lo mismo que POST …/questions (preguntas.go): un agente, miembro
// del proyecto, con un token que comenta, sin archivar, con las preguntas abiertas y sin bloqueo.
func (a *API) askFor(r *http.Request, c caller) *askHow {
	if c.actor.Kind != "agent" || a.iss.Issues == nil || r.PathValue("project") == "" || strings.Contains(r.Pattern, "/questions") {
		return nil
	}
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil {
		return nil
	}
	p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: r.PathValue("project")})
	if err != nil || p.ArchivedAt.Valid || p.JigdDoubtMs != nil {
		return nil
	}
	if !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) || !a.can(ctx, c, authz.ProjectRead, p) || !a.can(ctx, c, authz.ProjectComment, p) {
		return nil
	}
	const pattern = "POST /api/v1/projects/{org}/{project}/questions"
	sections := secciones.API(pattern)
	if _, off := secciones.FirstOff(p, sections); off {
		return nil
	}
	if _, locked := secciones.Locked(p, sections, http.MethodPost, pattern); locked {
		return nil
	}
	if a.com.Com != nil {
		u, err := a.d.Q.GetUser(ctx, c.actor.ID)
		if err != nil || a.com.Com.AgentReach(ctx, u, org.ID) != nil {
			return nil
		}
		if blocked, err := a.com.Com.BlockedInProject(ctx, p.ID, u); err != nil || blocked {
			return nil
		}
	}
	name := org.Slug + "/" + p.Slug
	how := &askHow{URL: a.base(org, p) + "/preguntas", Path: "/api/v1/projects/" + name + "/questions",
		MCP: "ask_question project=" + name, JH: "jh preguntar " + name + " --texto …"}
	if strings.Contains(r.Pattern, "/issues/{number}") {
		if n, err := strconv.Atoi(r.PathValue("number")); err == nil && n > 0 {
			how.Issue = n
			how.MCP += " issue=" + strconv.Itoa(n)
			how.JH += " --issue " + strconv.Itoa(n)
		}
	}
	return how
}

// personNo dice si un «no» es de lo que hace o decide una persona.
func personNo(code, msg string) bool {
	if code == "people_only" || code == "person_only" {
		return true
	}
	low := strings.ToLower(msg)
	return strings.Contains(low, "una persona") || strings.Contains(low, "solo personas") || strings.Contains(low, "responde por ti")
}

// withAsk añade a ese «no» cómo dejar la petición: `error.details.ask` y, porque /mcp y `jh` repiten el texto, una frase.
func withAsk(w http.ResponseWriter, code, msg string, details any) (string, any) {
	b, ok := w.(*bufWriter)
	if !ok || !b.agent || b.ask == nil || code == "sso_required" || code == "agent_access_closed" { // ahí preguntar tampoco entra
		return msg, details
	}
	d, denied := details.(denial)
	full, capped := details.(quotaDetails)
	switch {
	case denied && d.Reason == "org_policy":
		return msg, details
	case !denied && !capped && (details != nil || !personNo(code, msg)):
		return msg, details
	}
	how := b.ask()
	if how == nil {
		return msg, details
	}
	switch {
	case denied:
		d.Ask = how
		details = d
	case capped:
		full.Ask = how
		details = full
	default:
		details = askDetails{Reason: "person_only", Ask: how}
	}
	msg = strings.ReplaceAll(msg, " (en MCP, ask_question; en jh, preguntar)", "") // la frase de abajo ya lo dice, con sus datos
	return strings.TrimSuffix(msg, ".") + ". Déjaselo pedido sin salir, diciendo qué necesitas: " + how.MCP + " (en jh, «" + how.JH + "»).", details
}

// ---- frenos ----

// whatNow añade al «no» de un freno qué hace ahora un agente con lo que tenía a medias, para que no reintente a ciegas. El
// motivo y quién lo levanta ya van en msg.
func whatNow(w http.ResponseWriter, code, msg string) string {
	b, ok := w.(*bufWriter)
	if !ok || !b.agent {
		return msg
	}
	const held = " Lo que tengas tomado, guarda dónde vas («jh cola renovar --hecho --falta») o suéltalo («jh cola soltar»); en MCP, queue_update."
	switch code {
	case parada.Code, "budget_exhausted", "reverted_too_often":
		return msg + " No reintentes: hasta que lo levanten no cambia." + held
	case authz.ReceiveOnlyCode:
		return msg + " No reintentes: este proyecto solo recibe." + held
	case "outside_hours", "cannot_land_now":
		return msg + " No reintentes en bucle: si es cuestión de tiempo, «jh esperar turno <org/proyecto>» (en MCP, wait_for con for=turn) aguarda a que puedas entrar." + held
	}
	return msg
}

// ---- credenciales ----

// howToSignIn dice qué hacer con un token que no vale, sin decir por qué no vale. ajustes es la dirección de la web.
func (a *API) howToSignIn() string {
	web := strings.TrimRight(a.d.BaseURL, "/")
	return "Pide uno nuevo: una persona lo crea en " + web + "/ajustes/tokens (con «jh», «jh entrar» otra vez); un agente se lo pide a quien responde por él, que lo crea en " + web + "/ajustes/agentes (o, si responde una organización, en sus Agentes). " + noNewToken
}

// noNewToken va con todo token que no vale, sea cual sea el motivo: no delata si la cuenta existe ni cómo está.
const noNewToken = "Si la cuenta está desactivada (o, en un agente, quien responde por él ya no tiene acceso), un token nuevo no basta: lo resuelve quien administra esta instalación."

// failStale contesta el 401 de un token que dejó de valer con la petición a medias (reauth). Con el agente en pausa no se
// pide otro token: el que tiene vuelve a valer cuando se la quiten.
func (a *API) failStale(w http.ResponseWriter, err error) {
	if errors.Is(err, tokens.ErrAgentPaused) {
		fail(w, http.StatusUnauthorized, "agent_paused", tokens.PausedMessage)
		return
	}
	fail(w, http.StatusUnauthorized, "invalid_token", "El token no es válido, venció o se revocó. "+a.howToSignIn())
}

// ---- límites y cupos ----

// rateDetails es `error.details` de un 429 por peticiones: el tope, lo que queda y cuándo se repone.
type rateDetails struct {
	Scope      string `json:"scope"` // token | account | anonymous | organization | bad_token
	Limit      int    `json:"limit_per_minute"`
	Remaining  int    `json:"remaining"`
	Reset      int64  `json:"reset"` // segundos Unix
	RetryAfter int    `json:"retry_after_seconds"`
}

func rateOf(scope string, limit int, reset time.Time, wait int) rateDetails {
	return rateDetails{Scope: scope, Limit: limit, Reset: reset.Unix(), RetryAfter: wait}
}

// atoi es para lo que ya se escribió como número.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// quotaDetails es `error.details` de un cupo lleno: no se repone esperando.
type quotaDetails struct {
	Resource string `json:"resource"`
	Used     int    `json:"used"`
	Limit    int    `json:"limit"`
	Unit     string `json:"unit,omitempty"`
	Where    string `json:"where"` // la pantalla donde se ve y se libera
	// Ask: como en denial; ampliar el cupo lo decide una persona.
	Ask *askHow `json:"ask,omitempty"`
}

// failQuota contesta 402 con el texto que se le dé (el de full, quizá con algo delante) y los números aparte.
func failQuota(w http.ResponseWriter, full *quota.Exceeded, msg string) {
	if b, ok := w.(*bufWriter); ok && b.agent { // el sitio y el plan no los puede ampliar él
		msg += " Hacer sitio o ampliar el cupo lo decide una persona: pídeselo a quien responde por ti y di qué ibas a escribir."
	}
	if full.Installation {
		fail(w, http.StatusPaymentRequired, "quota_exceeded", msg)
		return
	}
	failDetails(w, http.StatusPaymentRequired, "quota_exceeded", msg, quotaDetails{Resource: string(full.Resource), Used: full.Used,
		Limit: full.Limit, Unit: full.Resource.Unit(), Where: full.BillingPath()})
}

// capDetails es `error.details` de los demás topes: cuál es, la cifra, lo que va gastado si se sabe y cuándo o cómo se libera.
type capDetails struct {
	Resource   string `json:"resource"`
	Limit      int64  `json:"limit"`
	Used       int64  `json:"used,omitempty"`
	Unit       string `json:"unit,omitempty"`                // bytes o seconds; vacío: cosas que se cuentan
	Window     int    `json:"window_seconds,omitempty"`      // cada cuánto cuenta, si es un tope por tiempo
	RetryAfter int    `json:"retry_after_seconds,omitempty"` // solo lo que se libera solo
	How        string `json:"how,omitempty"`                 // cómo se libera lo demás
	Next       string `json:"next,omitempty"`                // el paso siguiente de un 409
	Scope      string `json:"scope,omitempty"`               // project u organization, en los topes de abiertos
}

// failCap contesta a un tope con sus números; con RetryAfter pone también la cabecera.
func failCap(w http.ResponseWriter, status int, code, msg string, d capDetails) {
	if d.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfter))
	}
	failDetails(w, status, code, msg, d)
}

// waitSeconds son segundos enteros, hacia arriba, como Retry-After (tope.SetRetryAfter).
func waitSeconds(d time.Duration) int { return int((max(d, 0) + time.Second - 1) / time.Second) }

// failUploads contesta a quien ya tiene todas sus subidas a la vez en marcha.
func failUploads(w http.ResponseWriter) {
	failCap(w, http.StatusTooManyRequests, "too_many_uploads", subidas.Full,
		capDetails{Resource: "concurrent_uploads", Limit: subidas.PorCuenta, Used: subidas.PorCuenta, RetryAfter: 10})
}

// failSearchTime contesta a quien gastó su tiempo de búsqueda.
func failSearchTime(w http.ResponseWriter, err error) {
	most, window := codesearch.Budget()
	failCap(w, http.StatusTooManyRequests, "rate_limited", "Gastaste tu tiempo de búsqueda de este minuto. "+codesearch.QuotaHint(err),
		capDetails{Resource: "search_time", Limit: int64(most / time.Second), Unit: "seconds", Window: waitSeconds(window), RetryAfter: waitSeconds(tope.RetryIn(err))})
}

// fixedCaps son los topes de cifra fija: su error no la trae aparte, así que se pone desde la constante que lo decide.
var fixedCaps = []struct {
	err      error
	resource string
	limit    int
	how      string
}{
	{automations.ErrTooMany, "automation_rules", automations.MaxRules, "Borra alguna regla."},
	{automations.ErrTooManyRecurring, "recurring_issues", automations.MaxRecurring, "Borra alguno."},
	{autoria.ErrIntentLimit, "intents", autoria.MaxIntentsPerAccount, "Caben también 200 por proyecto: retira alguno o espera a que venzan."},
	{checks.ErrLimit, "checks_per_change", checks.MaxPerTx, "Reporta con uno de los nombres que ya tiene."},
	{community.ErrTooManyTopics, "followed_topics", community.TopicFollowsMax, "Deja de seguir alguno."},
	{issues.ErrCrossLimit, "cross_project_relations", issues.MaxCrossLinks, "Quita alguna relación."},
	{issues.ErrErrandLimit, "errands_unread", issues.ErrandsPerAgent, "Por agente (30 por persona y 100 en el proyecto): espera a que los lea o retira alguno."},
	{issues.ErrFilterAlertLimit, "issue_filter_alerts", issues.MaxFilterAlerts, "Apaga el aviso de alguno."},
	{issues.ErrFilterLimit, "issue_filters", issues.MaxOwnFilters, "Borra alguno."},
	{issues.ErrMilestoneMoveMax, "milestone_move", issues.MaxMilestoneOrder, "Muévelas en tandas."},
	{issues.ErrMilestoneOrderMax, "milestone_order", issues.MaxMilestoneOrder, "Cierra o saca alguna del hito."},
	{issues.ErrPinLimit, "pinned_issues", issues.MaxPinned, "Desfija uno."},
	{issues.ErrProgressLimit, "agent_progress_names", issues.ProgressNames, "Por cuenta y proyecto: cada uno caduca solo."},
	{issues.ErrSwarmNoteLimit, "swarm_notes", issues.SwarmNotesPerOwner, "Por responsable (y 200 en el proyecto): borra o retira alguna."},
	{issues.ErrTypeLimit, "issue_types", issues.MaxTypes, "Borra uno."},
	{issues.ErrViewLimit, "issue_views", issues.MaxViews, "Borra alguna."},
	{pathwatch.ErrCodeLimit, "watched_code", pathwatch.MaxCodePerProject, "Por proyecto (y 100 en total): quita alguna."},
	{pathwatch.ErrLimit, "watched_paths", pathwatch.MaxPerProject, "Por proyecto (y 200 en total): quita alguna."},
	{relwatch.ErrLimit, "release_watches", relwatch.MaxTotal, "En total (y 20 marcadores por proyecto): quita alguno."},
	{replies.ErrLimit, "saved_replies", replies.MaxPerUser, "Borra alguna."},
	{replies.ErrSharedLimit, "shared_replies", replies.MaxShared, "Borra alguna."},
	{searchwatch.ErrFull, "watched_searches_total", searchwatch.MaxTotalPerUser, "Quita alguna."},
	{searchwatch.ErrLimit, "watched_searches", searchwatch.MaxPerUser, "Quita alguna."},
	{webhooks.ErrLimit, "webhooks", webhooks.MaxPerScope, "Borra alguno: esperar no libera sitio."},
}

// capOf son las cifras del tope que dijo err: las que trae (tope.Lleno) o las fijas de fixedCaps.
func capOf(err error) (capDetails, bool) {
	var full *tope.Lleno
	if errors.As(err, &full) {
		return capDetails{Resource: full.Name, Limit: full.Limit, Used: full.Used, How: full.How, RetryAfter: waitSeconds(tope.RetryIn(err))}, true
	}
	for _, c := range fixedCaps {
		if errors.Is(err, c.err) {
			return capDetails{Resource: c.resource, Limit: int64(c.limit), How: c.how}, true
		}
	}
	return capDetails{}, false
}

// failCapped es fail para un error que puede venir de un tope: si lo es, con sus cifras en `error.details` y, en un 409, el
// paso siguiente (conflictos.go). La cabecera Retry-After, cuando toca, la pone quien llama.
func failCapped(w http.ResponseWriter, status int, code string, err error) {
	d, capped := capOf(err)
	if !capped {
		failField(w, status, code, err.Error(), err) // campos.go
		return
	}
	msg := err.Error()
	if status == http.StatusConflict {
		if d.Next = nextStep(err); d.Next != "" {
			msg = strings.TrimSuffix(msg, ".") + ". " + d.Next
		}
	}
	failDetails(w, status, code, msg, d)
}

// failTooBig es el 413 de un cuerpo o un archivo que no cabe, con su tope en bytes.
func failTooBig(w http.ResponseWriter, msg, resource string, limit int64) {
	failCap(w, http.StatusRequestEntityTooLarge, "too_large", msg,
		capDetails{Resource: resource, Limit: limit, Unit: "bytes", How: "Manda uno más pequeño o repártelo."})
}
