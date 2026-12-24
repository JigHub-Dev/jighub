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
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/push"
	"jighub/internal/runners"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tokens"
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
var ErrNotMember = errors.New("si el enjambre está listo lo ven los miembros del proyecto")

// ErrHours: el plazo pedido no vale.
var ErrHours = errors.New("las horas van de 1 a 48")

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
func (r Report) Summary() string {
	stops, rest := r.Blockers(), len(r.Items)-r.Blockers()
	switch {
	case stops == 1:
		return "No está listo: hay 1 cosa que lo va a parar."
	case stops > 1:
		return "No está listo: hay " + strconv.Itoa(stops) + " cosas que lo van a parar."
	case len(r.Missing) > 0:
		return "Sin comprobar del todo: no se pudo leer " + strings.Join(r.Missing, ", ") + "."
	case rest == 1:
		return "Listo, con 1 cosa que conviene mirar."
	case rest > 1:
		return "Listo, con " + strconv.Itoa(rest) + " cosas que conviene mirar."
	}
	return "Todo listo para esta noche."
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
		g.add(Item{Kind: "archived", Level: Stops, Title: "El proyecto está archivado: no entra ningún cambio",
			Fix: "Desarchívalo en sus ajustes.", Path: g.base + "/ajustes"})
	}
	if g.p.JigdUnlinkedName != nil || g.p.JigdDoubtMs != nil {
		g.add(Item{Kind: "unlinked", Level: Stops, Title: "El proyecto no tiene un enlace seguro con su código en jig",
			Fix: "Quien es dueña de la organización decide en la web qué proyecto de jig es.", Path: g.base + "/ajustes"})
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
		g.missing("la parada", err)
		return
	}
	title := "El enjambre está parado"
	if h.ByHandle != "" {
		title += " por @" + h.ByHandle
	}
	if h.Reason != "" {
		title += ": " + line(h.Reason)
	}
	g.add(Item{Kind: "halted", Level: Stops, Title: title, Fix: "Reanúdalo en la pantalla Enjambre (pide los ajustes del proyecto).",
		Path: g.base + "/enjambre"})
}

func (g *gather) freeze() {
	if g.Freeze == nil {
		return
	}
	windows, err := g.Freeze.List(g.ctx, g.p.ID)
	if err != nil {
		g.missing("las congelaciones", err)
		return
	}
	for _, w := range windows {
		if !w.Ends.After(g.now) || !w.Starts.Before(g.until) {
			continue
		}
		title := "Congelado " + w.Scope() + " hasta el " + congelacion.When(w.Ends)
		if w.Starts.After(g.now) {
			title = "Se congela " + w.Scope() + " el " + congelacion.When(w.Starts)
		}
		if w.Reason != "" {
			title += ": " + line(w.Reason)
		}
		level := Watch
		if w.Trunk == "" || w.Trunk == congelacion.Principal {
			level = Stops
		}
		g.add(Item{Kind: "frozen", Level: level, Title: title, Fix: "Quita o acorta la ventana, o abre un pase a quien deba entrar.",
			Path: g.base + "/congelacion"})
	}
}

func (g *gather) queue() {
	if g.Issues == nil {
		return
	}
	href := g.base + "/issues/cola"
	if secciones.Off(g.p, secciones.Issues) {
		g.add(Item{Kind: "queue_off", Level: Watch, Title: "Issues está apagado: no hay cola de la que tomar tareas",
			Fix: "Si el enjambre reparte por la cola, enciende Issues en los ajustes.", Path: g.base + "/ajustes"})
		return
	}
	limits, err := g.Issues.QueueLimits(g.ctx, g.cp)
	if err != nil {
		g.missing("la cola", err)
		return
	}
	if limits.Pause.On() {
		title := "El reparto de la cola está pausado"
		if limits.Pause.By != "" {
			title += " por @" + limits.Pause.By
		}
		if limits.Pause.Reason != "" {
			title += ": " + line(limits.Pause.Reason)
		}
		g.add(Item{Kind: "queue_paused", Level: Stops, Title: title, Fix: "Reanuda el reparto en «Cola de agentes».", Path: href})
	}
	items, err := g.Issues.Queue(g.ctx, g.cp)
	if err != nil {
		g.missing("la cola", err)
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
		return []Item{{Kind: "queue_empty", Level: Stops, Title: "La cola está vacía: los agentes no tendrán de dónde tomar",
			Fix: "Pon issues en la cola."}}
	}
	type group struct {
		kind, title, fix string
		numbers          []int
	}
	groups := []*group{
		{kind: "queue_unmatched", title: "ningún agente las puede tomar", fix: "Cambia su talla, nivel, carpetas o lo que piden saber, o las reglas del agente."},
		{kind: "queue_exhausted", title: "agotaron sus intentos", fix: "Mira lo que se probó y pulsa «Devolver a la cola»."},
		{kind: "queue_capped", title: "pasaron su tope de tokens o de tiempo", fix: "Sube el tope o vuelve a ponerlas en la cola."},
		{kind: "queue_blocked", title: "están bloqueadas por otro issue abierto", fix: "Cierra o encola lo que las bloquea."},
		{kind: "queue_asking", title: "esperan la respuesta a una pregunta", fix: "Contesta la pregunta."},
		{kind: "queue_changed", title: "cambiaron de texto y no se reparten", fix: "Léelas y vuelve a ponerlas en la cola."},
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
		out = append(out, Item{Kind: "queue_nothing", Level: Stops, Title: "De lo que hay en la cola no se puede tomar nada",
			Fix: "Arregla lo de abajo o pon tareas nuevas."})
	case ready == 0:
		out = append(out, Item{Kind: "queue_nothing_left", Level: Watch,
			Title: "No queda nada libre en la cola: solo lo ya tomado (" + strconv.Itoa(taken) + ")", Fix: "Pon más tareas si quieres que sigan."})
	}
	for _, gr := range groups {
		if n := len(gr.numbers); n > 0 {
			title := "Tareas en la cola que " + gr.title + ": " + numbers(gr.numbers)
			if n == 1 {
				title = "1 tarea de la cola con problema (" + gr.title + "): " + numbers(gr.numbers)
			}
			out = append(out, Item{Kind: gr.kind, Level: Watch, Title: title, Fix: gr.fix})
		}
	}
	return out
}

func numbers(list []int) string {
	var out []string
	for _, n := range list[:min(len(list), maxNumbers)] {
		out = append(out, "#"+strconv.Itoa(n))
	}
	s := strings.Join(out, ", ")
	if more := len(list) - maxNumbers; more > 0 {
		s += " y " + strconv.Itoa(more) + " más"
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
		g.missing("los presupuestos", err)
		return
	}
	for _, s := range states {
		who, agent := "del proyecto", ""
		if s.Agent != nil {
			who, agent = "de @"+s.Handle, s.Handle
		}
		switch {
		case s.Stopped():
			g.add(Item{Kind: "budget", Level: Stops, Agent: agent, Title: "Presupuesto de tokens " + who + " agotado: está frenado",
				Fix: "Solo una persona levanta el freno, en «Gasto».", Path: g.base + "/gasto"})
		case s.Warning():
			g.add(Item{Kind: "budget_low", Level: Watch, Agent: agent,
				Title: "Presupuesto de tokens " + who + " casi agotado: lleva el " + strconv.Itoa(s.Percent()) + " %",
				Fix:   "Súbelo antes de irte si no quieres que se frene a media noche.", Path: g.base + "/gasto"})
		}
	}
}

// breakers son los agentes a los que la cola no da tareas por reversiones (internal/issues/cortacircuitos.go).
func (g *gather) breakers() {
	rows, err := g.Q.BreakerStopsOpen(g.ctx, g.p.ID)
	if err != nil {
		g.missing("el cortacircuitos de la cola", err)
		return
	}
	for _, r := range rows {
		g.add(Item{Kind: "breaker", Level: Stops, Agent: r.Agent, Title: "La cola no le da tareas a @" + r.Agent + ": le revirtieron demasiados cambios",
			Fix: "Una persona con los ajustes lo vuelve a habilitar en la cola.", Path: g.base + "/issues/cola"})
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
		g.missing("tus agentes", err)
		return
	}
	ofOrg, err := g.Q.ListAgentsOfOrg(g.ctx, &g.p.OrgID)
	if err != nil {
		g.missing("los agentes de la organización", err)
		return
	}
	for _, agent := range append(mine, ofOrg...) {
		if agent.DisabledAt.Valid || agent.DeletedAt.Valid {
			continue
		}
		responds, err := g.Authz.RespondsFor(g.ctx, a.ID, agent)
		if err != nil {
			g.missing("tus agentes", err)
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
		g.add(Item{Kind: "no_agents", Level: Watch, Title: "Ningún agente tuyo tiene rol en este proyecto (los de otras personas no se miran aquí)",
			Fix: "Si esperas que trabaje uno tuyo, dale un rol en el proyecto.", Path: "/ajustes/agentes"})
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
		g.missing("tus agentes", err)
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
	stop := func(kind, title, fix string) {
		g.add(Item{Kind: kind, Level: Stops, Agent: a.Handle, Title: title, Fix: fix, Path: path})
	}
	if a.QuarantinedAt.Valid {
		stop("agent_quarantined", "@"+a.Handle+" está en cuarentena", "Lo decide la administración de la instalación.")
		return
	}
	if a.PausedAt.Valid {
		stop("agent_paused", "@"+a.Handle+" está en pausa: no puede ni leer", "Quítale la pausa en su página.")
	}
	if a.HaltedAt.Valid {
		stop("agent_halted", "@"+a.Handle+" está parado", "Reanúdalo en su página.")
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
		g.missing("los topes", err)
		return
	}
	switch {
	case st.Big != nil:
		stop("agent_limit", st.Motivo(), "Reanúdalo en su página.")
	case st.HourFull:
		g.add(Item{Kind: "agent_limit_hour", Level: Watch, Agent: a.Handle, Title: st.Motivo(),
			Fix: "Se quita solo; si esta noche va a necesitar más, sube su tope.", Path: path})
	}
}

// token mira hasta cuándo tiene el agente un token que hoy le deje tomar tareas y entrar cambios aquí.
func (g *gather) token(a store.User, path string) {
	list, err := g.Q.ListTokensOfUser(g.ctx, a.ID)
	if err != nil {
		g.missing("los tokens", err)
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
	item := func(kind string, level Level, title, fix string) []Item {
		return []Item{{Kind: kind, Level: level, Agent: handle, Title: "@" + handle + " " + title, Fix: fix}}
	}
	last := take
	if land.After(last) {
		last = land
	}
	switch {
	case last.IsZero():
		return item("agent_no_token", Stops, "no tiene un token vigente que sirva en este proyecto", "Créale un token en su página.")
	case last.Before(until):
		return item("agent_token_expires", Stops, "tiene un token que vence antes de la mañana, el "+stamp(last), "Renueva su token en su página.")
	case land.IsZero():
		return item("agent_cannot_land", Watch, "puede tomar tareas pero no entrar cambios", "Revisa su rol y los permisos de su token.")
	case land.Before(until):
		return item("agent_token_expires", Stops, "deja de poder entrar cambios el "+stamp(land)+", antes de la mañana", "Renueva su token en su página.")
	case take.Before(until):
		return item("agent_cannot_take", Watch, "no puede tomar tareas de la cola toda la noche", "Dale a su token el permiso de comentar.")
	}
	return nil
}

func stamp(t time.Time) string { return t.UTC().Format("02/01 15:04") + " UTC" }

func (g *gather) hours(a store.User, path string) {
	s, err := horario.Load(g.ctx, g.Q, a.ID)
	if err != nil {
		g.missing("los horarios", err)
		return
	}
	if s == nil {
		return
	}
	i, bad, err := hoursItem(a.Handle, *s, g.now, g.until)
	if err != nil {
		g.missing("los horarios", err)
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
	i := Item{Kind: "agent_hours", Level: Watch, Agent: handle, Fix: "Cambia su horario en su página si tiene que trabajar esta noche."}
	switch {
	case starts.IsZero():
		i.Level, i.Title = Stops, "El horario de @"+handle+" no cubre la noche: "+s.String()
	case starts.After(now) && !stops.IsZero():
		i.Title = "@" + handle + " solo puede trabajar desde el " + horario.When(starts) + " hasta el " + horario.When(stops)
	case starts.After(now):
		i.Title = "@" + handle + " no puede trabajar hasta el " + horario.When(starts)
	case !stops.IsZero():
		i.Title = "@" + handle + " deja de poder trabajar el " + horario.When(stops)
	default:
		return Item{}, false, nil
	}
	return i, true, nil
}

// alerts avisa de las alertas de atasco apagadas: sin ellas nadie se entera de que se paró.
func (g *gather) alerts() {
	set, _, err := atasco.SettingsOf(g.ctx, g.Q, g.p.ID)
	if err != nil {
		g.missing("los umbrales de las alertas", err)
		return
	}
	var off []string
	if set.NoLandMinutes == 0 {
		off = append(off, "«no entra nada»")
	}
	if set.RedMinutes == 0 {
		off = append(off, "«rojo que dura»")
	}
	if len(off) > 0 {
		g.add(Item{Kind: "alerts_off", Level: Watch, Title: "Alertas de atasco apagadas: " + strings.Join(off, " y "),
			Fix: "Enciéndelas: sin ellas, un enjambre atascado no avisa.", Path: g.base + "/ajustes/alertas"})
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
		g.missing("tus avisos", err)
		return
	}
	if level == string(notify.LevelSilent) {
		g.add(Item{Kind: "notice_muted", Level: Watch, Title: "Tienes este proyecto en silencio: no te llegarán sus avisos",
			Fix: "Cambia cómo sigues el proyecto.", Path: "/ajustes/avisos"})
		return
	}
	devices, err := g.Q.ListPushDevices(g.ctx, a.ID)
	if err != nil {
		g.missing("tus avisos", err)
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
		g.missing("tus avisos", err)
		return
	}
	if err == nil && g.MailOn && prefs.EmailImmediate {
		return
	}
	if len(phones) > 0 {
		g.add(quietItem(from, to, g.now, g.MailOn))
		return
	}
	g.add(Item{Kind: "no_notice", Level: Watch, Title: "No tienes ningún aviso encendido que te saque de la web: si algo se para, no te enteras",
		Fix: "Enciende los avisos del teléfono o el correo enseguida.", Path: "/ajustes/avisos"})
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
	when := "entra en horas de silencio el " + horario.When(from) + ", hasta el " + horario.When(to)
	if !from.After(now) {
		when = "está en horas de silencio hasta el " + horario.When(to)
	}
	fix := "Quita o acorta las horas de silencio del teléfono."
	if mail {
		fix = "Quita o acorta las horas de silencio del teléfono, o enciende el correo enseguida."
	}
	return Item{Kind: "notice_quiet", Level: Watch, Title: "Tu único aviso es el teléfono y " + when + ": lo que se pare en ese rato no suena hasta entonces",
		Fix: fix, Path: "/ajustes/telefono"}
}

// live es lo que ya pasa ahora: el vistazo (el tronco en rojo, lo que espera a una persona y lo atascado).
func (g *gather) live() {
	f, err := g.JD.Folders(g.ctx, g.p.JigdProject)
	if err != nil {
		g.missing("jig", err)
		g.add(Item{Kind: "jig_down", Level: Stops, Title: "jig no contesta: no se puede entrar cambios ni ver el tronco",
			Fix: "Comprueba que el servidor de jig esté en marcha.", Path: g.base + "/enjambre"})
		return
	}
	v := g.Sources.Sources.Load(g.ctx, g.actor, g.p, g.cp, g.base, f.Folders)
	for _, what := range v.Missing {
		if !slices.Contains(g.r.Missing, what) {
			g.r.Missing = append(g.r.Missing, what)
		}
	}
	for _, i := range vistaItems(v, g.base) {
		g.add(i)
	}
}

// waitingFix es qué hacer con cada cosa que espera a una persona.
var waitingFix = map[vistazo.Kind]string{
	vistazo.Question:   "Contéstala.",
	vistazo.Approval:   "Apruébalo o recházalo.",
	vistazo.HeldChange: "Decide si se deshace.",
	vistazo.Deployment: "Da o niega el visto bueno.",
	vistazo.Task:       "Aprueba la tarea o quítala.",
}

// vistaItems toma del vistazo lo que importa para la noche. Los topes y presupuestos se miran aparte, antes de que frenen.
func vistaItems(v vistazo.View, base string) []Item {
	var out []Item
	for _, i := range v.Stuck {
		switch i.Kind {
		case vistazo.Red:
			out = append(out, Item{Kind: "red", Level: Stops, Agent: i.Agent, Title: "El tronco está en rojo: " + i.Title,
				Fix: "Que alguien lo tome: arreglarlo, revertirlo o repartirlo como tarea.", Path: i.Path})
		}
	}
	list := func(items []vistazo.Item, fix func(vistazo.Kind) string) {
		n := 0
		for _, i := range items {
			how := fix(i.Kind)
			if how == "" {
				continue
			}
			if n++; n > maxListed {
				continue
			}
			out = append(out, Item{Kind: string(i.Kind), Level: Watch, Agent: i.Agent, Title: i.Kind.Label() + ": " + i.Title, Fix: how, Path: i.Path})
		}
		if more := n - maxListed; more > 0 {
			out = append(out, Item{Kind: "more", Level: Watch, Title: "Y " + strconv.Itoa(more) + " cosas más como estas", Fix: "Míralas en el enjambre.",
				Path: base + "/enjambre"})
		}
	}
	list(v.Waiting, func(k vistazo.Kind) string { return waitingFix[k] })
	list(v.Stuck, func(k vistazo.Kind) string {
		switch k {
		case vistazo.Stalled, vistazo.NoSignal:
			return "Mira si su agente sigue vivo; si no, suelta su tarea."
		case vistazo.SaysStuck:
			return "Mándale un recado o desbloquéalo."
		case vistazo.QueueStuck, vistazo.Blocked, vistazo.Alert:
			return "Míralo y destrábalo antes de irte."
		}
		return ""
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
		g.missing("las ejecuciones en espera", err)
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
		g.missing("las máquinas", ferr)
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
	const fix = "Enciende el ejecutor de la máquina o revisa su conexión."
	switch {
	case online > 0:
	case waiting > 0:
		return Item{Kind: "machines", Level: Stops, Fix: fix,
			Title: fmt.Sprintf("Ejecuciones esperando máquina: %d, y ninguna máquina da señales", waiting)}, true
	case registered > 0:
		return Item{Kind: "machines_quiet", Level: Watch, Fix: fix, Title: "Ninguna máquina del proyecto da señales"}, true
	}
	return Item{}, false
}

// line deja un texto ajeno en una línea y sin caracteres que no se ven.
func line(s string) string {
	s, _ = issues.VisibleLine(claves.Redact(s)) // antes de recortar: media clave ya no se reconoce
	return strings.Join(strings.Fields(s), " ")
}
