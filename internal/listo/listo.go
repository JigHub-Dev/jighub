// Package listo contesta, antes de irse a dormir, «¿está todo listo para que el enjambre trabaje esta noche?»: qué lo va a
// parar o a frenar hasta la mañana, con qué hacer y dónde. No guarda ni arregla nada: junta lo que jighub ya calcula (el
// vistazo, la cola, las congelaciones, los agentes de quien pregunta, las máquinas, las alertas y sus avisos), cada cosa con el
// permiso que pide donde se ve. Es de los miembros; lo de cada agente, solo de quien responde por él.
package listo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/atasco"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/congelacion"
	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/push"
	"jighub/internal/runners"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/topesagente"
	"jighub/internal/vistazo"
)

const (
	// DefaultHours es lo que se toma por «la noche» si no se dice; MaxHours, lo más que se mira.
	DefaultHours = 10
	MaxHours     = 48

	maxListed  = 8 // cosas de una misma clase que se nombran; el resto se cuenta
	maxNumbers = 5 // issues que se nombran en una línea
)

// ErrNotMember: el detalle del enjambre es de los miembros.
var ErrNotMember = idioma.NuevoError(textos.OrgDReadyNotMember)

// ErrHours: el plazo pedido no vale.
var ErrHours = idioma.NuevoError(textos.OrgDReadyHoursRange)

// Level dice cuánto pesa una cosa. Los valores son los de la API.
type Level string

const (
	Stops Level = "para" // lo va a parar
	Watch Level = "ojo"  // puede frenarlo, o conviene mirarlo antes
)

// Item es una cosa que mirar antes de irse.
type Item struct {
	Kind  string // clase estable, la de la API
	Level Level
	Agent string // vacío si no es de un agente
	Title string // una línea; puede llevar texto que escribió un agente
	Fix   string // qué hacer
	Path  string // dónde, desde la raíz del sitio

	title, fix say // para escribir Title y Fix en otro idioma
}

// say escribe una frase en el idioma de ctx.
type say = func(context.Context) string

// enEspanol es el idioma de Title, Fix, Summary y Missing: los de la API.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// item escribe Title y Fix en español y guarda cómo escribirlos en otro idioma.
func item(i Item, title, fix say) Item {
	i.title, i.fix = title, fix
	i.Title, i.Fix = title(enEspanol), fix(enEspanol)
	return i
}

// TitleIn es Title en el idioma de ctx.
func (i Item) TitleIn(ctx context.Context) string {
	if i.title == nil {
		return i.Title
	}
	return i.title(ctx)
}

// FixIn es Fix en el idioma de ctx.
func (i Item) FixIn(ctx context.Context) string {
	if i.fix == nil {
		return i.Fix
	}
	return i.fix(ctx)
}

// sources son los nombres que puede llevar Missing, también los que anota el vistazo.
var sources = []idioma.Texto{
	textos.OrgDMissStop, textos.OrgDMissFreezes, textos.OrgDMissQueue, textos.OrgDMissBudgets, textos.OrgDMissBreaker,
	textos.OrgDMissYourAgents, textos.OrgDMissOrgAgents, textos.OrgDMissTokens, textos.OrgDMissLimits, textos.OrgDMissHours,
	textos.OrgDMissThresholds, textos.OrgDMissNotices, textos.OrgDMissJig, textos.OrgDMissWaitingRuns, textos.OrgDMissMachines,
	textos.OrgDMissVerify, textos.OrgDMissBoard, textos.OrgDMissLandQueue, textos.OrgDMissApprovals, textos.OrgDMissOtherTrunks,
	textos.OrgDMissQuestions, textos.OrgDMissDeploys, textos.OrgDMissTasks, textos.OrgDMissTrunk, textos.OrgDMissSnags,
	textos.OrgDMissStallAlerts, textos.OrgDMissAgentSays,
}

// MissingIn es Missing en el idioma de ctx.
func (r Report) MissingIn(ctx context.Context) []string {
	out := slices.Clone(r.Missing)
	for i, what := range out {
		for _, t := range sources {
			if t.En(idioma.ES) == what {
				out[i] = t.T(ctx)
				break
			}
		}
	}
	return out
}

// Report es la respuesta. Missing son las fuentes que no se pudieron leer: con alguna no se puede decir que esté listo.
type Report struct {
	Until time.Time
	Hours int
	Items []Item // lo que lo para, primero
	// Agents son los agentes por los que responde quien pregunta que se miraron aquí. AgentsSkipped: no se miraron (quien
	// pregunta es un agente, o su token no llega a sus agentes).
	Agents        int
	AgentsSkipped bool
	Missing       []string
}

// Blockers es cuántas cosas lo van a parar.
func (r Report) Blockers() int {
	n := 0
	for _, i := range r.Items {
		if i.Level == Stops {
			n++
		}
	}
	return n
}

// Ready dice si nada lo para y se pudo mirar todo.
func (r Report) Ready() bool { return r.Blockers() == 0 && len(r.Missing) == 0 }

// Summary es la respuesta en una frase.
func (r Report) Summary() string { return r.SummaryIn(enEspanol) }

// SummaryIn es Summary en el idioma de ctx.
func (r Report) SummaryIn(ctx context.Context) string {
	stops, rest := r.Blockers(), len(r.Items)-r.Blockers()
	switch {
	case stops > 0:
		return textos.OrgDReadyBlockers.T(ctx, stops)
	case len(r.Missing) > 0:
		return textos.OrgDReadyUnchecked.T(ctx, strings.Join(r.MissingIn(ctx), ", "))
	case rest > 0:
		return textos.OrgDReadyWith.T(ctx, rest)
	}
	return textos.OrgDReadyAll.T(ctx)
}

// ParseHours lee las horas pedidas; vacío son DefaultHours.
func ParseHours(v string) (int, error) {
	if v == "" {
		return DefaultHours, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > MaxHours {
		return DefaultHours, ErrHours
	}
	return n, nil
}

// Sources son los del vistazo y lo que él no mira. Los punteros nil se saltan: esa instalación no tiene esa parte.
type Sources struct {
	vistazo.Sources
	Freeze *congelacion.Service
	MailOn bool // la instalación envía correo
}

type gather struct {
	Sources
	ctx   context.Context
	actor authz.Actor
	p     store.Project
	cp    conv.Project
	base  string // «/organización/proyecto»
	now   time.Time
	until time.Time
	r     Report
}

// Load mira el proyecto para actor, con la noche de `hours` horas desde ahora. base es «/organización/proyecto».
func (s Sources) Load(ctx context.Context, actor authz.Actor, p store.Project, cp conv.Project, base string, hours int) (Report, error) {
	if actor.IsAnonymous() || !s.Authz.Member(ctx, actor, authz.ProjectRes(p)) {
		return Report{}, ErrNotMember
	}
	now := time.Now()
	g := &gather{Sources: s, ctx: ctx, actor: actor, p: p, cp: cp, base: base, now: now, until: now.Add(time.Duration(hours) * time.Hour)}
	g.r = Report{Until: g.until, Hours: hours}
	linked := g.project()
	g.halt()
	g.freeze()
	g.queue()
	g.budgets()
	g.breakers()
	g.agents()
	g.alerts()
	g.notice()
	if linked && s.JD != nil {
		g.live()
		g.machines()
	}
	slices.SortStableFunc(g.r.Items, func(a, b Item) int { return rank(a) - rank(b) })
	return g.r, nil
}

func rank(i Item) int {
	if i.Level == Stops {
		return 0
	}
	return 1
}

func (g *gather) add(i Item) { g.r.Items = append(g.r.Items, i) }

// missing anota una fuente que falló. Lo que este jig no sabe hacer no es un fallo.
func (g *gather) missing(what string, err error) {
	var je *jigd.Error
	if errors.As(err, &je) && (je.Code == jigd.CodeOutdated || je.Code == "Unsupported") {
		return
	}
	slog.WarnContext(g.ctx, "listo para la noche: fuente sin leer", "fuente", what, "proyecto", g.p.Slug, "error", err)
	if !slices.Contains(g.r.Missing, what) {
		g.r.Missing = append(g.r.Missing, what)
	}
}

// project mira si el proyecto puede recibir trabajo y dice si se le puede preguntar a jig por él.
func (g *gather) project() bool {
	if g.p.ArchivedAt.Valid {
		g.add(item(Item{Kind: "archived", Level: Stops, Path: g.base + "/ajustes"}, textos.OrgDArchived.T, textos.OrgDArchivedFix.T))
	}
	if g.p.JigdUnlinkedName != nil || g.p.JigdDoubtMs != nil {
		g.add(item(Item{Kind: "unlinked", Level: Stops, Path: g.base + "/ajustes"}, textos.OrgDUnlinked.T, textos.OrgDUnlinkedFix.T))
		return false
	}
	return true
}

func (g *gather) halt() {
	h, err := g.Q.GetProjectHalt(g.ctx, g.p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		g.missing(textos.OrgDMissStop.En(idioma.ES), err)
		return
	}
	title := func(ctx context.Context) string {
		s := textos.OrgDHalted.T(ctx)
		if h.ByHandle != "" {
			s += textos.OrgDByWho.T(ctx, h.ByHandle)
		}
		if h.Reason != "" {
			s += ": " + line(h.Reason)
		}
		return s
	}
	g.add(item(Item{Kind: "halted", Level: Stops, Path: g.base + "/enjambre"}, title, textos.OrgDHaltedFix.T))
}

func (g *gather) freeze() {
	if g.Freeze == nil {
		return
	}
	windows, err := g.Freeze.List(g.ctx, g.p.ID)
	if err != nil {
		g.missing(textos.OrgDMissFreezes.En(idioma.ES), err)
		return
	}
	for _, w := range windows {
		if !w.Ends.After(g.now) || !w.Starts.Before(g.until) {
			continue
		}
		title := func(ctx context.Context) string {
			s := ""
			if w.Starts.After(g.now) {
				s = textos.OrgDFreezesAt.T(ctx, w.ScopeIn(ctx), textos.EntregaACuando(ctx, w.Starts))
			} else {
				s = textos.OrgDFrozenUntil.T(ctx, w.ScopeIn(ctx), textos.EntregaACuando(ctx, w.Ends))
			}
			if w.Reason != "" {
				s += ": " + line(w.Reason)
			}
			return s
		}
		level := Watch
		if w.Trunk == "" || w.Trunk == congelacion.Principal {
			level = Stops
		}
		g.add(item(Item{Kind: "frozen", Level: level, Path: g.base + "/congelacion"}, title, textos.OrgDFrozenFix.T))
	}
}

func (g *gather) queue() {
	if g.Issues == nil {
		return
	}
	href := g.base + "/issues/cola"
	if secciones.Off(g.p, secciones.Issues) {
		g.add(item(Item{Kind: "queue_off", Level: Watch, Path: g.base + "/ajustes"}, textos.OrgDQueueOff.T, textos.OrgDQueueOffFix.T))
		return
	}
	limits, err := g.Issues.QueueLimits(g.ctx, g.cp)
	if err != nil {
		g.missing(textos.OrgDMissQueue.En(idioma.ES), err)
		return
	}
	if limits.Pause.On() {
		title := func(ctx context.Context) string {
			s := textos.OrgDQueuePaused.T(ctx)
			if limits.Pause.By != "" {
				s += textos.OrgDByWho.T(ctx, limits.Pause.By)
			}
			if limits.Pause.Reason != "" {
				s += ": " + line(limits.Pause.Reason)
			}
			return s
		}
		g.add(item(Item{Kind: "queue_paused", Level: Stops, Path: href}, title, textos.OrgDQueuePausedFix.T))
	}
	items, err := g.Issues.Queue(g.ctx, g.cp)
	if err != nil {
		g.missing(textos.OrgDMissQueue.En(idioma.ES), err)
		return
	}
	for _, i := range queueItems(items) {
		i.Path = href
		g.add(i)
	}
}

// queueItems dice qué tiene de malo la cola. La pausa va aparte: aquí se mira lo que habría al reanudar.
func queueItems(list []issues.QueueItem) []Item {
	if len(list) == 0 {
		return []Item{item(Item{Kind: "queue_empty", Level: Stops}, textos.OrgDQueueEmpty.T, textos.OrgDQueueEmptyFix.T)}
	}
	type group struct {
		kind       string
		title, fix idioma.Texto
		numbers    []int
	}
	groups := []*group{
		{kind: "queue_unmatched", title: textos.OrgDWhyUnmatched, fix: textos.OrgDWhyUnmatchedFix},
		{kind: "queue_exhausted", title: textos.OrgDWhyExhausted, fix: textos.OrgDWhyExhaustedFix},
		{kind: "queue_capped", title: textos.OrgDWhyCapped, fix: textos.OrgDWhyCappedFix},
		{kind: "queue_blocked", title: textos.OrgDWhyBlocked, fix: textos.OrgDWhyBlockedFix},
		{kind: "queue_asking", title: textos.OrgDWhyAsking, fix: textos.OrgDWhyAskingFix},
		{kind: "queue_changed", title: textos.OrgDWhyChanged, fix: textos.OrgDWhyChangedFix},
	}
	ready, taken := 0, 0
	for _, i := range list {
		var at int
		switch {
		case i.Holder != "":
			taken++
			continue
		case i.Changed:
			at = 5
		case i.Exhausted():
			at = 1
		case i.Awaiting: // entregada: no es trabajo que repartir ni un problema
			continue
		case i.Cap.Over():
			at = 2
		case i.Blocked:
			at = 3
		case i.Asking:
			at = 4
		case i.Unmatched != "":
			at = 0
		case i.PartsQueued: // repartida en sub-issues, que están en esta misma lista
			continue
		default:
			ready++
			continue
		}
		groups[at].numbers = append(groups[at].numbers, i.Number)
	}
	var out []Item
	switch {
	case ready == 0 && taken == 0:
		out = append(out, item(Item{Kind: "queue_nothing", Level: Stops}, textos.OrgDQueueNothing.T, textos.OrgDQueueNothingFix.T))
	case ready == 0:
		out = append(out, item(Item{Kind: "queue_nothing_left", Level: Watch},
			func(ctx context.Context) string { return textos.OrgDQueueNoneLeft.T(ctx, taken) }, textos.OrgDQueueNoneLeftFix.T))
	}
	for _, gr := range groups {
		if n := len(gr.numbers); n > 0 {
			title := func(ctx context.Context) string {
				if n == 1 {
					return textos.OrgDQueueGroupOne.T(ctx, gr.title.T(ctx), numbers(ctx, gr.numbers))
				}
				return textos.OrgDQueueGroup.T(ctx, gr.title.T(ctx), numbers(ctx, gr.numbers))
			}
			out = append(out, item(Item{Kind: gr.kind, Level: Watch}, title, gr.fix.T))
		}
	}
	return out
}

func numbers(ctx context.Context, list []int) string {
	var out []string
	for _, n := range list[:min(len(list), maxNumbers)] {
		out = append(out, "#"+strconv.Itoa(n))
	}
	s := strings.Join(out, ", ")
	if more := len(list) - maxNumbers; more > 0 {
		s = textos.OrgDAndMore.T(ctx, s, more)
	}
	return s
}

// budgets son los presupuestos de tokens frenados o a punto, como los enseña «Gasto» a los miembros.
func (g *gather) budgets() {
	if g.Budgets == nil {
		return
	}
	states, err := g.Budgets.List(g.ctx, g.p)
	if err != nil {
		g.missing(textos.OrgDMissBudgets.En(idioma.ES), err)
		return
	}
	for _, s := range states {
		agent := ""
		if s.Agent != nil {
			agent = s.Handle
		}
		who := func(ctx context.Context) string {
			if s.Agent != nil {
				return textos.OrgDBudgetAgent.T(ctx, s.Handle)
			}
			return textos.OrgDBudgetProject.T(ctx)
		}
		switch {
		case s.Stopped():
			g.add(item(Item{Kind: "budget", Level: Stops, Agent: agent, Path: g.base + "/gasto"},
				func(ctx context.Context) string { return textos.OrgDBudgetOut.T(ctx, who(ctx)) }, textos.OrgDBudgetOutFix.T))
		case s.Warning():
			g.add(item(Item{Kind: "budget_low", Level: Watch, Agent: agent, Path: g.base + "/gasto"},
				func(ctx context.Context) string { return textos.OrgDBudgetLow.T(ctx, who(ctx), s.Percent()) }, textos.OrgDBudgetLowFix.T))
		}
	}
}

// breakers son los agentes a los que la cola no da tareas por reversiones (internal/issues/cortacircuitos.go).
func (g *gather) breakers() {
	rows, err := g.Q.BreakerStopsOpen(g.ctx, g.p.ID)
	if err != nil {
		g.missing(textos.OrgDMissBreaker.En(idioma.ES), err)
		return
	}
	for _, r := range rows {
		g.add(item(Item{Kind: "breaker", Level: Stops, Agent: r.Agent, Path: g.base + "/issues/cola"},
			func(ctx context.Context) string { return textos.OrgDBreaker.T(ctx, r.Agent) }, textos.OrgDBreakerFix.T))
	}
}

// agents mira los agentes por los que responde quien pregunta y que tienen rol en el proyecto. Los de otros no se miran.
func (g *gather) agents() {
	a := g.actor
	if !a.IsHuman() || a.Token != nil && !g.Authz.Can(g.ctx, a, authz.AccountSessions, authz.UserRes(a.ID)) {
		g.r.AgentsSkipped = true
		return
	}
	mine, err := g.Q.ListAgentsOfUser(g.ctx, &a.ID)
	if err != nil {
		g.missing(textos.OrgDMissYourAgents.En(idioma.ES), err)
		return
	}
	ofOrg, err := g.Q.ListAgentsOfOrg(g.ctx, &g.p.OrgID)
	if err != nil {
		g.missing(textos.OrgDMissOrgAgents.En(idioma.ES), err)
		return
	}
	for _, agent := range append(mine, ofOrg...) {
		if agent.DisabledAt.Valid || agent.DeletedAt.Valid {
			continue
		}
		responds, err := g.Authz.RespondsFor(g.ctx, a.ID, agent)
		if err != nil {
			g.missing(textos.OrgDMissYourAgents.En(idioma.ES), err)
			return
		}
		if !responds || a.Token == nil && !g.Authz.Can(g.ctx, a, authz.AgentManage, authz.AgentRes(agent)) {
			continue
		}
		if !g.here(agent) {
			continue
		}
		g.r.Agents++
		g.agent(agent)
	}
	if g.r.Agents == 0 {
		g.add(item(Item{Kind: "no_agents", Level: Watch, Path: "/ajustes/agentes"}, textos.OrgDNoAgentsHere.T, textos.OrgDNoAgentsHereFix.T))
	}
}

// here dice si el agente tiene rol en el proyecto. En pausa authz no le reconoce nada, así que se mira el rol asignado.
func (g *gather) here(agent store.User) bool {
	if !agent.PausedAt.Valid {
		who := authz.ActorOf(agent)
		who.Disabled = false // en cuarentena también se dice
		return g.Authz.Member(authz.WithoutSession(g.ctx), who, authz.ProjectRes(g.p))
	}
	roles, err := g.Q.RolesOfUserOnProject(g.ctx, store.RolesOfUserOnProjectParams{ProjectID: g.p.ID, UserID: &agent.ID})
	if err == nil && len(roles) > 0 {
		return true
	}
	if err == nil {
		if _, err = g.Q.GetOrgMemberRole(g.ctx, store.GetOrgMemberRoleParams{OrgID: g.p.OrgID, UserID: agent.ID}); err == nil {
			return true
		}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		g.missing(textos.OrgDMissYourAgents.En(idioma.ES), err)
	}
	return false
}

func (g *gather) agentPath(a store.User) string {
	if a.ResponsibleOrgID != nil {
		return "/orgs/" + g.cp.OrgSlug + "/agentes/" + a.Handle
	}
	return "/ajustes/agentes/" + a.Handle
}

func (g *gather) agent(a store.User) {
	path := g.agentPath(a)
	stop := func(kind string, title idioma.Con1[string], fix idioma.Texto) {
		g.add(item(Item{Kind: kind, Level: Stops, Agent: a.Handle, Path: path},
			func(ctx context.Context) string { return title.T(ctx, a.Handle) }, fix.T))
	}
	if a.QuarantinedAt.Valid {
		stop("agent_quarantined", textos.OrgDQuarantined, textos.OrgDQuarantinedFix)
		return
	}
	if a.PausedAt.Valid {
		stop("agent_paused", textos.OrgDPaused, textos.OrgDPausedFix)
	}
	if a.HaltedAt.Valid {
		stop("agent_halted", textos.OrgDStopped, textos.OrgDResumeFix)
	}
	if !a.PausedAt.Valid { // en pausa ningún token le deja nada: no se sabe cómo está el suyo
		g.token(a, path)
	}
	g.hours(a, path)
	if g.Limits == nil {
		return
	}
	st, err := g.Limits.State(g.ctx, a.ID, a.Handle, g.Limits.Clock())
	if err != nil {
		g.missing(textos.OrgDMissLimits.En(idioma.ES), err)
		return
	}
	reason := func(ctx context.Context) string { return limitReason(ctx, st) }
	switch {
	case st.Big != nil:
		g.add(item(Item{Kind: "agent_limit", Level: Stops, Agent: a.Handle, Path: path}, reason, textos.OrgDResumeFix.T))
	case st.HourFull:
		g.add(item(Item{Kind: "agent_limit_hour", Level: Watch, Agent: a.Handle, Path: path}, reason, textos.OrgDLimitHourFix.T))
	}
}

// limitReason es st.Motivo en el idioma de ctx.
func limitReason(ctx context.Context, st topesagente.State) string {
	switch {
	case idioma.Actual(ctx) == idioma.ES:
		return st.Motivo()
	case st.Big != nil:
		return textos.OrgDLimitBig.T(ctx, st.Big.Tx, st.Big.Files, st.MaxFiles)
	case st.HourFull:
		return textos.OrgDLimitHour.T(ctx, st.PerHour, idioma.DiaHora(ctx, st.Until.Local()))
	}
	return ""
}

// token mira hasta cuándo tiene el agente un token que hoy le deje tomar tareas y entrar cambios aquí.
func (g *gather) token(a store.User, path string) {
	list, err := g.Q.ListTokensOfUser(g.ctx, a.ID)
	if err != nil {
		g.missing(textos.OrgDMissTokens.En(idioma.ES), err)
		return
	}
	ctx, res := authz.WithoutSession(g.ctx), authz.ProjectRes(g.p)
	var take, land time.Time
	for _, t := range list {
		ends := t.ExpiresAt.Time
		if t.RevokedAt.Valid || !ends.After(g.now) {
			continue
		}
		with := authz.ActorOf(a).WithToken(tokens.ScopeOf(t))
		if ends.After(take) && g.Authz.Can(ctx, with, authz.ProjectComment, res) {
			take = ends
		}
		if ends.After(land) && g.Authz.Can(ctx, with, authz.ProjectLand, res) {
			land = ends
		}
	}
	for _, i := range tokenItems(a.Handle, take, land, g.until) {
		i.Path = path
		g.add(i)
	}
}

// tokenItems juzga los vencimientos: take y land son hasta cuándo puede tomar tareas y entrar cambios (cero: ahora no puede).
func tokenItems(handle string, take, land, until time.Time) []Item {
	one := func(kind string, level Level, title say, fix idioma.Texto) []Item {
		return []Item{item(Item{Kind: kind, Level: level, Agent: handle}, title, fix.T)}
	}
	who := func(t idioma.Con1[string]) say {
		return func(ctx context.Context) string { return t.T(ctx, handle) }
	}
	last := take
	if land.After(last) {
		last = land
	}
	switch {
	case last.IsZero():
		return one("agent_no_token", Stops, who(textos.OrgDNoToken), textos.OrgDNoTokenFix)
	case last.Before(until):
		return one("agent_token_expires", Stops,
			func(ctx context.Context) string { return textos.OrgDTokenExpires.T(ctx, handle, stamp(ctx, last)) }, textos.OrgDRenewTokenFix)
	case land.IsZero():
		return one("agent_cannot_land", Watch, who(textos.OrgDCannotLand), textos.OrgDCannotLandFix)
	case land.Before(until):
		return one("agent_token_expires", Stops,
			func(ctx context.Context) string { return textos.OrgDStopsLanding.T(ctx, handle, stamp(ctx, land)) }, textos.OrgDRenewTokenFix)
	case take.Before(until):
		return one("agent_cannot_take", Watch, who(textos.OrgDCannotTake), textos.OrgDCannotTakeFix)
	}
	return nil
}

func stamp(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) == idioma.ES {
		return t.UTC().Format("02/01 15:04") + " UTC"
	}
	return t.UTC().Format("Jan 2, 15:04") + " UTC"
}

// whenIn es horario.When en el idioma de ctx.
func whenIn(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) == idioma.ES {
		return horario.When(t)
	}
	return fmt.Sprintf("%s (%s, UTC%s)", t.Format("Monday, January 2 at 15:04"), t.Location(), t.Format("-07:00"))
}

// scheduleIn es Schedule.String en el idioma de ctx.
func scheduleIn(ctx context.Context, s horario.Schedule) string {
	if idioma.Actual(ctx) == idioma.ES {
		return s.String()
	}
	var days []string
	for i := range 7 {
		if d := time.Weekday((i + 1) % 7); s.Has(d) {
			days = append(days, d.String())
		}
	}
	hours := textos.OrgDHoursAllDay.T(ctx)
	if s.From != s.To {
		hours = textos.OrgDHoursRange.T(ctx, horario.Clock(s.From), horario.Clock(s.To))
	}
	return strings.Join(days, ", ") + " " + hours + " (" + s.Zone + ")"
}

func (g *gather) hours(a store.User, path string) {
	s, err := horario.Load(g.ctx, g.Q, a.ID)
	if err != nil {
		g.missing(textos.OrgDMissHours.En(idioma.ES), err)
		return
	}
	if s == nil {
		return
	}
	i, bad, err := hoursItem(a.Handle, *s, g.now, g.until)
	if err != nil {
		g.missing(textos.OrgDMissHours.En(idioma.ES), err)
		return
	}
	if bad {
		i.Path = path
		g.add(i)
	}
}

// hoursItem dice si el horario deja al agente sin parte de la noche.
func hoursItem(handle string, s horario.Schedule, now, until time.Time) (Item, bool, error) {
	starts, stops, err := s.Within(now, until)
	if err != nil {
		return Item{}, false, err
	}
	i := Item{Kind: "agent_hours", Level: Watch, Agent: handle}
	var title say
	switch {
	case starts.IsZero():
		i.Level = Stops
		title = func(ctx context.Context) string { return textos.OrgDHoursNone.T(ctx, handle, scheduleIn(ctx, s)) }
	case starts.After(now) && !stops.IsZero():
		title = func(ctx context.Context) string {
			return textos.OrgDHoursWindow.T(ctx, handle, whenIn(ctx, starts), whenIn(ctx, stops))
		}
	case starts.After(now):
		title = func(ctx context.Context) string { return textos.OrgDHoursStarts.T(ctx, handle, whenIn(ctx, starts)) }
	case !stops.IsZero():
		title = func(ctx context.Context) string { return textos.OrgDHoursEnds.T(ctx, handle, whenIn(ctx, stops)) }
	default:
		return Item{}, false, nil
	}
	return item(i, title, textos.OrgDHoursFix.T), true, nil
}

// alerts avisa de las alertas de atasco apagadas: sin ellas nadie se entera de que se paró.
func (g *gather) alerts() {
	set, _, err := atasco.SettingsOf(g.ctx, g.Q, g.p.ID)
	if err != nil {
		g.missing(textos.OrgDMissThresholds.En(idioma.ES), err)
		return
	}
	var off []idioma.Texto
	if set.NoLandMinutes == 0 {
		off = append(off, textos.OrgDAlertNoLand)
	}
	if set.RedMinutes == 0 {
		off = append(off, textos.OrgDAlertRed)
	}
	if len(off) > 0 {
		title := func(ctx context.Context) string {
			names := make([]string, len(off))
			for i, t := range off {
				names[i] = t.T(ctx)
			}
			return textos.OrgDAlertsOff.T(ctx, strings.Join(names, textos.OrgDAnd.T(ctx)))
		}
		g.add(item(Item{Kind: "alerts_off", Level: Watch, Path: g.base + "/ajustes/alertas"}, title, textos.OrgDAlertsOffFix.T))
	}
}

// notice mira que a quien pregunta le pueda llegar algo de noche: el teléfono, fuera de sus horas de silencio, o el correo
// enseguida.
func (g *gather) notice() {
	a := g.actor
	if !a.IsHuman() || a.Token != nil && !g.Authz.Can(g.ctx, a, authz.UserRead, authz.UserRes(a.ID)) {
		return
	}
	level, err := g.Q.GetSubscriptionLevel(g.ctx, store.GetSubscriptionLevelParams{UserID: a.ID, ProjectID: g.p.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		g.missing(textos.OrgDMissNotices.En(idioma.ES), err)
		return
	}
	if level == string(notify.LevelSilent) {
		g.add(item(Item{Kind: "notice_muted", Level: Watch, Path: "/ajustes/avisos"}, textos.OrgDMuted.T, textos.OrgDMutedFix.T))
		return
	}
	devices, err := g.Q.ListPushDevices(g.ctx, a.ID)
	if err != nil {
		g.missing(textos.OrgDMissNotices.En(idioma.ES), err)
		return
	}
	var phones []store.PushDevice // los que sonarían si algo se para
	for _, d := range devices {
		if d.Live && (d.PushDevice.Broken || d.PushDevice.Questions || d.PushDevice.SwarmStall) {
			phones = append(phones, d.PushDevice)
		}
	}
	from, to := silence(phones, g.now, g.until)
	if len(phones) > 0 && from.IsZero() {
		return
	}
	prefs, err := g.Q.GetPrefs(g.ctx, a.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		g.missing(textos.OrgDMissNotices.En(idioma.ES), err)
		return
	}
	if err == nil && g.MailOn && prefs.EmailImmediate {
		return
	}
	if len(phones) > 0 {
		g.add(quietItem(from, to, g.now, g.MailOn))
		return
	}
	g.add(item(Item{Kind: "no_notice", Level: Watch, Path: "/ajustes/avisos"}, textos.OrgDNoNotice.T, textos.OrgDNoNoticeFix.T))
}

// silence es el primer rato de [now, until) en el que todos esos dispositivos están en horas de silencio; from es cero si
// no lo hay o no hay dispositivos.
func silence(devices []store.PushDevice, now, until time.Time) (from, to time.Time) {
	for m := now; len(devices) > 0 && m.Before(until); m = m.Add(time.Minute) {
		var end time.Time
		quiet := 0
		for _, d := range devices {
			e, ok := push.QuietUntil(m, d)
			if !ok {
				break
			}
			quiet++
			if end.IsZero() || e.Before(end) {
				end = e
			}
		}
		if quiet == len(devices) {
			return m.In(end.Location()), end
		}
	}
	return time.Time{}, time.Time{}
}

// quietItem dice que el único aviso, el teléfono, calla parte de la noche: de from a to.
func quietItem(from, to, now time.Time, mail bool) Item {
	title := func(ctx context.Context) string {
		when := ""
		if from.After(now) {
			when = textos.OrgDQuietStarts.T(ctx, whenIn(ctx, from), whenIn(ctx, to))
		} else {
			when = textos.OrgDQuietNow.T(ctx, whenIn(ctx, to))
		}
		return textos.OrgDQuietTitle.T(ctx, when)
	}
	fix := textos.OrgDQuietFix
	if mail {
		fix = textos.OrgDQuietFixMail
	}
	return item(Item{Kind: "notice_quiet", Level: Watch, Path: "/ajustes/telefono"}, title, fix.T)
}

// live es lo que ya pasa ahora: el vistazo (el tronco en rojo, lo que espera a una persona y lo atascado).
func (g *gather) live() {
	f, err := g.JD.Folders(g.ctx, g.p.JigdProject)
	if err != nil {
		g.missing(textos.OrgDMissJig.En(idioma.ES), err)
		g.add(item(Item{Kind: "jig_down", Level: Stops, Path: g.base + "/enjambre"}, textos.OrgDJigDown.T, textos.OrgDJigDownFix.T))
		return
	}
	v := g.Sources.Sources.Load(g.ctx, g.actor, g.p, g.cp, g.base, f.Folders)
	for _, what := range v.Missing {
		if !slices.Contains(g.r.Missing, what) {
			g.r.Missing = append(g.r.Missing, what)
		}
	}
	for _, i := range vistaItems(g.ctx, v, g.base) {
		g.add(i)
	}
}

// waitingFix es qué hacer con cada cosa que espera a una persona.
var waitingFix = map[vistazo.Kind]idioma.Texto{
	vistazo.Question:   textos.OrgDFixQuestion,
	vistazo.Approval:   textos.OrgDFixApproval,
	vistazo.HeldChange: textos.OrgDFixHeld,
	vistazo.Deployment: textos.OrgDFixDeploy,
	vistazo.Task:       textos.OrgDFixTask,
}

// vistaItems toma del vistazo lo que importa para la noche. Los topes y presupuestos se miran aparte, antes de que frenen.
func vistaItems(ctx context.Context, v vistazo.View, base string) []Item {
	var out []Item
	for _, i := range v.Stuck {
		switch i.Kind {
		case vistazo.Red:
			out = append(out, item(Item{Kind: "red", Level: Stops, Agent: i.Agent, Path: i.Path},
				func(ctx context.Context) string { return textos.OrgDTrunkRed.T(ctx, i.Title) }, textos.OrgDTrunkRedFix.T))
		}
	}
	list := func(items []vistazo.Item, fix func(vistazo.Kind) (idioma.Texto, bool)) {
		n := 0
		for _, i := range items {
			how, ok := fix(i.Kind)
			if !ok {
				continue
			}
			if n++; n > maxListed {
				continue
			}
			title := func(ctx context.Context) string {
				return i.Kind.Label(ctx) + ": " + i.Title
			}
			out = append(out, item(Item{Kind: string(i.Kind), Level: Watch, Agent: i.Agent, Path: i.Path}, title, how.T))
		}
		if more := n - maxListed; more > 0 {
			out = append(out, item(Item{Kind: "more", Level: Watch, Path: base + "/enjambre"},
				func(ctx context.Context) string { return textos.OrgDMoreLikeThese.T(ctx, more) }, textos.OrgDSeeSwarm.T))
		}
	}
	list(v.Waiting, func(k vistazo.Kind) (idioma.Texto, bool) {
		t, ok := waitingFix[k]
		return t, ok
	})
	list(v.Stuck, func(k vistazo.Kind) (idioma.Texto, bool) {
		switch k {
		case vistazo.Stalled, vistazo.NoSignal:
			return textos.OrgDFixStalled, true
		case vistazo.SaysStuck:
			return textos.OrgDFixSaysStuck, true
		case vistazo.QueueStuck, vistazo.Blocked, vistazo.Alert:
			return textos.OrgDFixStuck, true
		}
		return idioma.Texto{}, false
	})
	return out
}

// machines: con ejecuciones esperando y ninguna máquina que dé señales, la noche se queda esperando.
func (g *gather) machines() {
	waiting := 0
	row, err := g.Q.StallRunnerQueue(g.ctx, g.p.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		g.missing(textos.OrgDMissWaitingRuns.En(idioma.ES), err)
		return
	default:
		waiting = int(row.Waiting)
	}
	live, err := g.JD.RunnerList(authz.AsSystem(g.ctx), g.p.JigdProject)
	if err != nil {
		slog.WarnContext(g.ctx, "listo para la noche: jig no dijo qué máquinas hay", "proyecto", g.p.Slug, "error", err)
	}
	fleet, ferr := runners.TestersOf(g.Q).Fleet(g.ctx, g.p, live, err == nil, g.now)
	if ferr != nil {
		g.missing(textos.OrgDMissMachines.En(idioma.ES), ferr)
		return
	}
	online := len(fleet.Others)
	for _, m := range fleet.Machines {
		if m.Online && m.CanRun {
			online++
		}
	}
	if i, bad := machineItem(online, len(fleet.Machines), waiting); bad {
		i.Path = g.base + "/tareas"
		g.add(i)
	}
}

func machineItem(online, registered, waiting int) (Item, bool) {
	switch {
	case online > 0:
	case waiting > 0:
		return item(Item{Kind: "machines", Level: Stops},
			func(ctx context.Context) string { return textos.OrgDMachinesWaiting.T(ctx, waiting) }, textos.OrgDMachinesFix.T), true
	case registered > 0:
		return item(Item{Kind: "machines_quiet", Level: Watch}, textos.OrgDMachinesQuiet.T, textos.OrgDMachinesFix.T), true
	}
	return Item{}, false
}

// line deja un texto ajeno en una línea y sin caracteres que no se ven.
func line(s string) string {
	s, _ = issues.VisibleLine(claves.Redact(s)) // antes de recortar: media clave ya no se reconoce
	return strings.Join(strings.Fields(s), " ")
}
