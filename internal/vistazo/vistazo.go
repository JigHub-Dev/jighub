// Package vistazo dice de un golpe cómo va el enjambre de un proyecto: qué está atascado y qué espera a una persona. No
// guarda nada: reúne lo que cada pantalla ya enseña por separado (cola de land, preguntas, aprobaciones, verificación,
// tropiezos, despliegues, tareas, presupuestos, topes y lo que cada agente dice de sí), cada cosa con el permiso que pide donde se
// ve. Lo usan la pantalla Enjambre y `GET …/swarm`, y por esa ruta `swarm_status` de /mcp y `jh enjambre`
// (docs/diseno/VISTAZO-DEL-ENJAMBRE.md).
package vistazo

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/deployments"
	"jighub/internal/enclaro"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/topesagente"
)

const (
	// StalledAfter es el tiempo sin señal tras el cual una carpeta cuenta como parada; la de un subagente, que vive minutos,
	// antes. El aviso a «Avisos» espera más (notify.StalledAfter): aquí quien mira ya está mirando.
	StalledAfter      = 30 * time.Minute
	ChildStalledAfter = 10 * time.Minute

	cutsWindow    = 24 * time.Hour     // un tropiezo más viejo ya no atasca a nadie: está en Tropiezos
	blockedWindow = 7 * 24 * time.Hour // lo aprobado que no pudo entrar y nadie recogió deja de salir
	maxCuts       = 5
	recentLands   = 80 // cambios del tronco en que se busca qué agentes trabajaron aquí
	titleRunes    = 200
)

// Kind es qué clase de cosa es. Los valores son los de la API.
type Kind string

// Las clases: primero las que esperan a una persona, después las que dicen que algo está atascado.
const (
	Question   Kind = "question"
	Approval   Kind = "approval"
	HeldChange Kind = "held_change"
	Deployment Kind = "deployment"
	Task       Kind = "task"
	Limit      Kind = "limit"
	Budget     Kind = "budget"

	Red         Kind = "red"
	Conflict    Kind = "conflict"
	CheckFailed Kind = "check_failed"
	Refused     Kind = "refused"
	QueueStuck  Kind = "queue_stuck"
	Blocked     Kind = "approval_blocked"
	Cut         Kind = "cut"
	Stalled     Kind = "stalled"
	NoSignal    Kind = "no_signal"
	Alert       Kind = "alert"       // un atasco que dura (internal/atasco)
	SaysStuck   Kind = "agent_stuck" // lo dice el propio agente (issues.AgentLine): es su palabra
)

var labels = map[Kind]idioma.Texto{
	Question: textos.EnjambreAccesoVistaPregunta, Approval: textos.EnjambreAccesoVistaAprobacion, HeldChange: textos.EnjambreAccesoVistaRetenido,
	Deployment: textos.EnjambreAccesoVistaDespliegue, Task: textos.EnjambreAccesoVistaTarea, Limit: textos.EnjambreAccesoVistaTope,
	Budget: textos.EnjambreAccesoVistaPresupuesto, Red: textos.EnjambreAccesoVistaTroncoRojo, Alert: textos.EnjambreAccesoVistaAtasco,
	Conflict: textos.EnjambreAccesoVistaChoque, CheckFailed: textos.EnjambreAccesoVistaNoCompilo, Refused: textos.EnjambreAccesoVistaRechazado,
	QueueStuck: textos.EnjambreAccesoVistaColaAtascada, Blocked: textos.EnjambreAccesoVistaNoPudoEntrar, Cut: textos.EnjambreAccesoVistaTropiezo,
	Stalled: textos.EnjambreAccesoVistaParado, NoSignal: textos.EnjambreAccesoVistaSinLatido, SaysStuck: textos.EnjambreAccesoVistaDiceAtascado,
}

// Label es cómo se llama la clase en pantalla.
func (k Kind) Label(ctx context.Context) string {
	if t, ok := labels[k]; ok {
		return t.T(ctx)
	}
	return string(k)
}

// Item es una cosa atascada o que espera a una persona.
type Item struct {
	Kind  Kind
	ID    string
	Agent string // vacío si no es de un agente
	Title string // una línea; puede llevar texto que escribió un agente
	Since time.Time
	Path  string // dónde se ve, desde la raíz del sitio; vacío si no hay pantalla para quien mira
}

// View es el vistazo. Missing son las fuentes que no se pudieron leer: con alguna, una lista vacía no quiere decir que no
// haya nada.
type View struct {
	Waiting []Item
	Stuck   []Item
	// Said es en qué dice cada agente que va (docs/diseno/AVANCE-DE-AGENTES.md): su palabra, lo atascado primero.
	Said    []issues.AgentLine
	Missing []string
	// Verify y Queue son lo que se leyó de jig para armarla, para quien las necesite enteras no las vuelva a pedir; nil si no
	// se leyeron.
	Verify *jigd.VerifyFull `json:"-"`
	Queue  *jigd.Queue      `json:"-"`
	// VerifyFailed y QueueFailed dicen que se pidió y no llegó: quien lo quiera entero no lo vuelve a pedir en la misma petición.
	VerifyFailed bool `json:"-"`
	QueueFailed  bool `json:"-"`
	// Signs es cómo va cada carpeta ocupada, con el tablero que ya se leyó.
	Signs map[string]Sign `json:"-"`
}

// Degraded dice que falta algo, para que quien guarde la vista no se quede con una a medias.
func (v View) Degraded() bool { return len(v.Missing) > 0 }

// Sign es cómo va una carpeta ocupada.
type Sign struct {
	Since    time.Time // desde cuándo está ocupada
	Last     time.Time // última señal de vida que se conoce; sin señal, el último latido
	Stalled  bool
	NoSignal bool
}

// Signs aplica la regla de parada a las carpetas ocupadas: con presencia sale de ella, sin presencia de las fotos, y quien
// espera a un subagente activo no está parado.
func Signs(folders []jigd.Folder, board jigd.Board, now time.Time) map[string]Sign {
	photos := map[string]jigd.BoardFolder{}
	for _, b := range board.Folders {
		photos[b.Folder] = b
	}
	nowMs := cmp.Or(board.NowMs, now.UnixMilli())
	out, parent := map[string]Sign{}, map[string]string{}
	for _, f := range folders {
		if f.State != "busy" || f.Agent == nil {
			continue
		}
		limit := StalledAfter
		if f.ParentFolder != nil && *f.ParentFolder != "" {
			limit, parent[f.Folder] = ChildStalledAfter, *f.ParentFolder
		}
		s := Sign{Since: at(f.BusySinceMs), Last: at(f.LastPhotoMs)}
		switch b, ok := photos[f.Folder]; {
		case f.Reported():
			s.Last, s.NoSignal, s.Stalled = at(f.ActiveMs), f.Expired, f.Presence.Idle(nowMs) > limit
			if s.NoSignal && f.SeenMs > 0 {
				s.Last = at(f.SeenMs)
			}
		case ok:
			s.Stalled = time.Duration(b.IdleS)*time.Second > limit
		case !s.Last.IsZero():
			s.Stalled = now.Sub(s.Last) > limit
		}
		out[f.Folder] = s
	}
	for changed := true; changed; {
		changed = false
		for child, up := range parent {
			c, p := out[child], out[up]
			if up != child && !c.Stalled && !c.NoSignal && p.Stalled {
				p.Stalled, changed = false, true
				out[up] = p
			}
		}
	}
	return out
}

func at(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// Sources son los servicios de los que sale el vistazo. Los punteros nil se saltan: esa instalación no tiene esa parte.
type Sources struct {
	Q           store.Querier
	Authz       *authz.Authorizer
	JD          *jigd.Client
	Issues      *issues.Service
	Deployments *deployments.Service
	Tasks       *tasks.Runs
	Limits      *topesagente.Service
	Budgets     *presupuesto.Service
}

type gather struct {
	Sources
	ctx     context.Context
	actor   authz.Actor
	p       store.Project
	cp      conv.Project
	base    string // «/organización/proyecto»
	now     time.Time
	folders []jigd.Folder
	view    View
}

// Load reúne el vistazo del proyecto. Es solo de miembros: a quien no lo es le llega vacío. folders son las carpetas que
// quien llama ya leyó de jig y base, «/organización/proyecto».
func (s Sources) Load(ctx context.Context, actor authz.Actor, p store.Project, cp conv.Project, base string, folders []jigd.Folder) View {
	if actor.IsAnonymous() || !s.Authz.Member(ctx, actor, authz.ProjectRes(p)) {
		return View{}
	}
	g := &gather{Sources: s, ctx: ctx, actor: actor, p: p, cp: cp, base: base, now: time.Now(), folders: folders}
	g.all((*gather).verification, (*gather).folderSigns, (*gather).queue, (*gather).approvals, (*gather).questions,
		(*gather).deployments, (*gather).tasks, (*gather).limits, (*gather).budgets, (*gather).cuts, (*gather).alerts, (*gather).said)
	g.sort()
	return g.view
}

// all corre las fuentes juntando lo que leen de la base (db.Juntas). Cada una apunta en su propia vista y después se suman en
// el orden de la lista, así el resultado no depende de cuál acabe antes.
func (g *gather) all(sources ...func(*gather)) {
	parts := make([]gather, len(sources))
	reads := make([]func(context.Context) error, len(sources))
	for i, source := range sources {
		reads[i] = func(ctx context.Context) error {
			parts[i] = *g
			parts[i].ctx = ctx
			source(&parts[i])
			return nil
		}
	}
	_ = db.Juntas(g.ctx, reads...)
	for _, part := range parts {
		g.view.add(part.view)
	}
}

// add suma a v lo que trae otra vista a medias.
func (v *View) add(o View) {
	v.Waiting = append(v.Waiting, o.Waiting...)
	v.Stuck = append(v.Stuck, o.Stuck...)
	v.Said = append(v.Said, o.Said...)
	for _, what := range o.Missing {
		if !slices.Contains(v.Missing, what) {
			v.Missing = append(v.Missing, what)
		}
	}
	v.Verify, v.Queue = cmp.Or(v.Verify, o.Verify), cmp.Or(v.Queue, o.Queue)
	v.VerifyFailed, v.QueueFailed = v.VerifyFailed || o.VerifyFailed, v.QueueFailed || o.QueueFailed
	if o.Signs != nil {
		v.Signs = o.Signs
	}
}

// missing anota una fuente que falló. Lo que este jig no sabe hacer, o no entrega, no es un fallo.
func (g *gather) missing(what string, err error) {
	var je *jigd.Error
	if errors.As(err, &je) && (je.Code == jigd.CodeOutdated || je.Code == "Unsupported") {
		return
	}
	slog.WarnContext(g.ctx, "vistazo: fuente sin leer", "fuente", what, "proyecto", g.p.Slug, "error", err)
	if !slices.Contains(g.view.Missing, what) {
		g.view.Missing = append(g.view.Missing, what)
	}
}

func (g *gather) wait(i Item) {
	i.Title = line(i.Title)
	g.view.Waiting = append(g.view.Waiting, i)
}

func (g *gather) stuck(i Item) {
	i.Title = line(i.Title)
	g.view.Stuck = append(g.view.Stuck, i)
}

// line deja un texto en una línea y sin caracteres que no se ven: mucho de esto lo escribió un agente.
func line(s string) string {
	s, _ = issues.VisibleLine(claves.Redact(s)) // antes de recortar: media clave ya no se reconoce
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > titleRunes {
		return string(r[:titleRunes-1]) + "…"
	}
	return s
}

func (g *gather) verification() {
	v, err := g.JD.VerifyFull(g.ctx, g.p.JigdProject)
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteVerificacion.T(g.ctx), err)
		g.view.VerifyFailed = true
		return
	}
	g.view.Verify = &v
	href := g.base + "/verificacion"
	if in := v.Incident; in != nil {
		i := Item{Kind: Red, ID: strconv.FormatInt(in.ID, 10), Title: cmp.Or(in.Summary, in.Reason, textos.EnjambreAccesoVistaPruebasFallan.T(g.ctx)), Since: at(in.OpenedMs), Path: g.base + "/incidentes/" + strconv.FormatInt(in.ID, 10)}
		if in.Responsible != nil {
			i.Agent = in.Responsible.Agent
		}
		g.stuck(i)
	}
	for _, h := range v.Held {
		title := textos.EnjambreAccesoVistaSinRevertir.T(g.ctx, h.Tx)
		if back := enclaro.Volvio(h.RevertedBy, h.BackBy, h.BackPaths, line); back != "" {
			title = textos.EnjambreAccesoVistaDecideQueHacer.T(g.ctx, h.Tx, back)
		}
		if len(h.Tests) > 0 {
			title += textos.EnjambreAccesoVistaFallan.T(g.ctx, strings.Join(h.Tests, ", "))
		}
		g.wait(Item{Kind: HeldChange, ID: "@" + strconv.FormatUint(h.Tx, 10), Agent: h.Agent, Title: title, Since: at(h.TimeMs), Path: href})
	}
}

// taskOf es lo que dice la carpeta que está haciendo.
func taskOf(ctx context.Context, f jigd.Folder) string {
	switch {
	case f.Subtask != nil && *f.Subtask != "":
		return *f.Subtask
	case f.Task != nil && *f.Task != "":
		return *f.Task
	}
	return textos.EnjambreAccesoVistaSinTarea.T(ctx)
}

func (g *gather) folderSigns() {
	board, err := g.JD.Board(g.ctx, g.p.JigdProject)
	if err != nil { // sin tablero quedan las fotos de `folders`
		g.missing(textos.EnjambreAccesoVistaFuenteTablero.T(g.ctx), err)
		board = jigd.Board{}
	}
	signs := Signs(g.folders, board, g.now)
	g.view.Signs = signs
	for _, f := range g.folders {
		s, ok := signs[f.Folder]
		if !ok {
			continue
		}
		i := Item{ID: f.Folder, Agent: *f.Agent, Title: taskOf(g.ctx, f), Since: s.Last, Path: g.base + "/enjambre"}
		switch {
		case s.NoSignal:
			i.Kind = NoSignal
		case s.Stalled:
			i.Kind = Stalled
		default:
			continue
		}
		g.stuck(i)
	}
}

// queue saca de la cola de land los choques y rojos de quien sigue en su carpeta, y lo que lleva demasiado esperando.
func (g *gather) queue() {
	q, err := g.JD.Queue(g.ctx, g.p.JigdProject)
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteCola.T(g.ctx), err)
		g.view.QueueFailed = true
		return
	}
	g.view.Queue = &q
	href := g.base + "/cola"
	busy := map[string]jigd.Folder{}
	for _, f := range g.folders {
		if f.State == "busy" && f.Agent != nil {
			busy[f.Folder] = f
		}
	}
	seen := map[string]bool{}
	for _, b := range q.Recent { // del más nuevo al más viejo: solo vale el último intento de cada carpeta
		for _, m := range b.Members {
			f, ok := busy[m.Folder]
			if !ok || seen[m.Folder] {
				continue
			}
			seen[m.Folder] = true
			if m.Agent != *f.Agent || b.StartedMs < f.BusySinceMs {
				continue // la carpeta ya es de otro, o de otra tarea
			}
			var kind Kind
			switch m.Outcome {
			case "conflict":
				kind = Conflict
			case "check_failed":
				kind = CheckFailed
			case "refused":
				kind = Refused
			default:
				continue
			}
			g.stuck(Item{Kind: kind, ID: m.Folder, Agent: m.Agent, Title: cmp.Or(m.Task, taskOf(g.ctx, f)), Since: at(b.StartedMs + b.TookMs), Path: href})
		}
	}
	limit := notify.StuckAfter.Milliseconds()
	if r := q.Running; r != nil && r.ElapsedMs > limit {
		var agents []string
		for _, m := range r.Members {
			if !slices.Contains(agents, m.Agent) {
				agents = append(agents, m.Agent)
			}
		}
		fase := textos.EnjambreAccesoVistaUniendose.T(g.ctx)
		if r.Phase == "check" {
			fase = textos.EnjambreAccesoVistaCompilando.T(g.ctx)
		}
		g.stuck(Item{Kind: QueueStuck, ID: "lote " + strconv.FormatInt(r.BatchID, 10), Title: textos.EnjambreAccesoVistaLoteSigue.T(g.ctx, strings.Join(agents, ", "), fase), // idioma: no
			Since: at(r.StartedMs), Path: href})
		return // quien espera detrás espera por este lote
	}
	for _, w := range q.Waiting {
		if w.SinceMs > limit {
			g.stuck(Item{Kind: QueueStuck, ID: w.Folder, Agent: w.Agent, Title: textos.EnjambreAccesoVistaEsperaTurno.T(g.ctx, w.Task),
				Since: g.now.Add(-time.Duration(w.SinceMs) * time.Millisecond), Path: href})
		}
	}
}

func (g *gather) approvals() {
	list, err := g.JD.Approvals(g.ctx, g.p.JigdProject)
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteAprobaciones.T(g.ctx), err)
		return
	}
	others, err := approvals.Others(g.ctx, g.JD, g.p.JigdProject)
	if err != nil { // lo de principal no se pierde porque otro tronco no conteste
		g.missing(textos.EnjambreAccesoVistaFuenteAprobacionesOtros.T(g.ctx), err)
	}
	held := make([]approvals.Held, 0, len(list)+len(others))
	for _, a := range list {
		held = append(held, approvals.Held{Approval: a})
	}
	for _, h := range append(held, others...) {
		a := h.Approval
		i := Item{ID: approvals.Subject(h.Trunk, a.ID), Agent: a.Agent, Title: tapado.Texto(a.Motive), Since: at(a.CreatedMs), Path: g.base + "/aprobaciones"}
		if zones := a.Zones(); len(zones) > 0 {
			i.Title += textos.EnjambreAccesoVistaZonas.T(g.ctx, strings.Join(zones, ", "))
		}
		switch {
		case a.Pending():
			i.Kind = Approval
			g.wait(i)
		case a.State == "blocked" && a.ReclaimedMs == nil && g.now.Sub(i.Since) < blockedWindow:
			i.Kind = Blocked
			g.stuck(i)
		}
	}
}

func (g *gather) questions() {
	if g.Issues == nil || secciones.Off(g.p, secciones.Issues) { // las preguntas van con la sección Issues
		return
	}
	list, err := g.Issues.Questions(g.ctx, g.cp, "")
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuentePreguntas.T(g.ctx), err)
		return
	}
	for _, q := range list {
		if q.State != issues.QuestionWaiting {
			continue
		}
		title := q.Text
		if q.Blocked {
			title = textos.EnjambreAccesoVistaParadoHastaRespuesta.T(g.ctx, title)
		}
		g.wait(Item{Kind: Question, ID: q.ID.String(), Agent: q.Agent, Title: title, Since: q.CreatedAt, Path: g.base + "/preguntas#p-" + q.ID.String()})
	}
}

func (g *gather) deployments() {
	if g.Deployments == nil || !g.Deployments.CanView(g.ctx, g.actor, g.p) {
		return
	}
	envs, err := g.Deployments.Overview(g.ctx, g.p, 0) // sin punta: aquí no se cuenta cuánto van por detrás
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteDespliegues.T(g.ctx), err)
		return
	}
	for _, e := range envs {
		for _, d := range e.Open {
			if d.State != deployments.StateRequested {
				continue
			}
			i := Item{Kind: Deployment, ID: d.ID.String(), Since: d.CreatedAt, Path: g.base + "/entornos/" + url.PathEscape(e.Name)}
			what := textos.EnjambreAccesoVistaDesplegar
			if d.Rollback {
				what = textos.EnjambreAccesoVistaVolver
			}
			i.Title = what.T(g.ctx, d.Tx, e.Name)
			switch {
			case d.Agent:
				i.Agent = d.RequestedBy
			case d.RequestedBy != "":
				i.Title += textos.EnjambreAccesoVistaLoPidio.T(g.ctx, d.RequestedBy)
			}
			g.wait(i)
		}
	}
}

// tasks son los guiones que no corren hasta que alguien que administra los apruebe.
func (g *gather) tasks() {
	if g.Tasks == nil || g.p.JigdUnlinkedName != nil || g.p.ArchivedAt.Valid {
		return
	}
	defs, err := tasks.Load(g.ctx, g.Tasks.Jig, g.p.JigdProject, 0)
	if errors.Is(err, tasks.ErrNoSupport) {
		return
	}
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteTareas.T(g.ctx), err)
		return
	}
	var accepts map[string]tasks.Acceptance
	if len(defs.Tasks) > 0 {
		if accepts, err = g.Tasks.Secrets.Acceptances(g.ctx, g.p.ID); err != nil {
			g.missing(textos.EnjambreAccesoVistaFuenteTareas.T(g.ctx), err)
			return
		}
	}
	clearance := g.Tasks.Clearances(g.p, defs.Tx, accepts)
	for _, d := range defs.Tasks {
		if d.Problem != "" {
			continue
		}
		hold, err := clearance(g.ctx, d)
		if err != nil {
			g.missing(textos.EnjambreAccesoVistaFuenteTareas.T(g.ctx), err)
			return
		}
		why := hold.Why
		if !hold.Waiting() {
			if len(d.On) == 0 && d.At == "" {
				continue // a mano corre sin aprobación
			}
			if accepts[d.Name].Covers(d) {
				continue
			}
			why = textos.EnjambreAccesoVistaCorreSola.T(g.ctx)
		}
		g.wait(Item{Kind: Task, ID: d.Name, Title: textos.EnjambreAccesoVistaEsperaAprobacion.T(g.ctx, d.Name, why), Path: g.base + "/tareas"})
	}
}

// limits son los agentes parados por un tope. Como su aviso, lo ve quien responde por él (su responsable o las dueñas de la
// organización) y el propio agente.
func (g *gather) limits() {
	if g.Limits == nil || !g.Authz.Can(g.ctx, g.actor, authz.UserRead, authz.UserRes(g.actor.ID)) {
		return
	}
	var agents []store.User
	own := g.actor.Kind == "agent" // quien mira es el agente
	if own {
		agents = []store.User{{ID: g.actor.ID, Handle: g.actor.Handle}}
	} else {
		mine, err := g.Q.ListAgentsOfUser(g.ctx, &g.actor.ID)
		if err != nil {
			g.missing(textos.EnjambreAccesoVistaFuenteTopes.T(g.ctx), err)
			return
		}
		agents = mine
		if role, err := g.Q.GetOrgMemberRole(g.ctx, store.GetOrgMemberRoleParams{OrgID: g.p.OrgID, UserID: g.actor.ID}); err == nil && role == string(authz.RoleOwner) {
			ofOrg, err := g.Q.ListAgentsOfOrg(g.ctx, &g.p.OrgID)
			if err != nil {
				g.missing(textos.EnjambreAccesoVistaFuenteTopes.T(g.ctx), err)
				return
			}
			agents = append(agents, ofOrg...)
		}
	}
	if len(agents) == 0 {
		return
	}
	here := g.agentsHere()
	states, failed := make([]topesagente.State, len(agents)), make([]error, len(agents))
	reads := make([]func(context.Context) error, len(agents))
	for k, a := range agents {
		reads[k] = func(ctx context.Context) error {
			states[k], failed[k] = g.Limits.State(ctx, a.ID, a.Handle, g.Limits.Clock())
			return nil
		}
	}
	_ = db.Juntas(g.ctx, reads...) // todos los agentes a la vez: cada fallo se mira abajo, en orden
	for k, a := range agents {
		st, err := states[k], failed[k]
		if err != nil {
			g.missing(textos.EnjambreAccesoVistaFuenteTopes.T(g.ctx), err)
			return
		}
		ofOrg := a.ResponsibleOrgID != nil && *a.ResponsibleOrgID == g.p.OrgID
		if !st.Stopped() || !own && !ofOrg && !here[a.Handle] && (st.Big == nil || st.Big.Project != g.p.ID) {
			continue // el tope es del agente: aquí sale si trabaja en este proyecto
		}
		i := Item{Kind: Limit, ID: a.Handle, Agent: a.Handle, Title: st.MotivoPara(g.ctx)}
		if !own {
			i.Path = "/ajustes/agentes/" + url.PathEscape(a.Handle)
		}
		g.wait(i)
	}
}

// budgets son los frenos por presupuesto de tokens puestos: solo los levanta una persona.
func (g *gather) budgets() {
	if g.Budgets == nil {
		return
	}
	states, err := g.Budgets.List(g.ctx, g.p)
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuentePresupuestos.T(g.ctx), err)
		return
	}
	for _, s := range states {
		if !s.Stopped() {
			continue
		}
		who := textos.EnjambreAccesoVistaPresupuestoProyecto
		if s.Agent != nil {
			who = textos.EnjambreAccesoVistaPresupuestoAgente
		}
		g.wait(Item{Kind: Budget, ID: s.ID.String(), Agent: s.Handle, Since: s.StoppedAt, Path: g.base + "/gasto",
			Title: who.T(g.ctx, presupuesto.Count(s.Tokens), presupuesto.PeriodName(s.Period))})
	}
}

// agentsHere son los agentes con carpeta en este proyecto o con cambios recientes en su tronco.
func (g *gather) agentsHere() map[string]bool {
	out := map[string]bool{}
	add := func(agent string) {
		name, _, _ := strings.Cut(agent, "/") // un subagente cuenta como su agente
		out[name] = true
	}
	for _, f := range g.folders {
		if f.State == "busy" && f.Agent != nil {
			add(*f.Agent)
		}
	}
	rows, err := g.Q.ListRecentTrunk(g.ctx, store.ListRecentTrunkParams{ProjectID: g.p.ID, Limit: recentLands})
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteTronco.T(g.ctx), err)
	}
	for _, r := range rows {
		add(r.Agent)
	}
	return out
}

// cuts son los tropiezos del último día que nadie ha marcado como resueltos, los más recientes primero.
func (g *gather) cuts() {
	cuts, _, err := g.JD.Cuts(g.ctx, g.p.JigdProject, "all", "")
	if jigd.CutsRefused(err) {
		return
	}
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteTropiezos.T(g.ctx), err)
		return
	}
	var items []Item
	for _, c := range cuts {
		here := c.Projects[g.p.JigdProject]
		if c.State == "resuelto" || here == 0 || c.Nameless() { // idioma: no
			continue
		}
		var agents []string
		var last int64
		for _, e := range c.Examples {
			if e.Project == nil || *e.Project != g.p.JigdProject {
				continue // los ejemplos de otro proyecto no salen aquí
			}
			last = max(last, e.Ms)
			if e.Agent != nil && *e.Agent != "" && *e.Agent != "?" && !slices.Contains(agents, *e.Agent) {
				agents = append(agents, *e.Agent)
			}
		}
		last = cmp.Or(last, c.LastMs)
		if g.now.Sub(at(last)) > cutsWindow {
			continue
		}
		title := c.Op + ": " + c.Message
		if here > 1 {
			title = textos.EnjambreAccesoVistaVeces.T(g.ctx, idioma.Numero(g.ctx, here)) + title
		}
		items = append(items, Item{Kind: Cut, ID: c.ID, Agent: strings.Join(agents, ", "), Title: title, Since: at(last), Path: g.base + "/enjambre/tropiezos"})
	}
	slices.SortStableFunc(items, func(a, b Item) int { return b.Since.Compare(a.Since) })
	for _, i := range items[:min(len(items), maxCuts)] {
		g.stuck(i)
	}
}

// alerts son los atascos que duran (internal/atasco, que mira cada pocos minutos). El del tronco en rojo ya sale por la
// verificación.
func (g *gather) alerts() {
	rows, err := g.Q.StallOpenAlerts(g.ctx, g.p.ID)
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteAlertas.T(g.ctx), err)
		return
	}
	for _, a := range rows {
		if a.Kind != "red" {
			g.stuck(Item{Kind: Alert, ID: strconv.FormatInt(a.ID, 10), Title: a.Title, Since: a.SinceAt.Time, Path: g.base + a.Path})
		}
	}
}

// said es lo que cada agente dice de sí. Quien dice estar atascado va además a lo atascado. No toca las señales de vida: una
// carpeta parada lo sigue estando diga lo que diga su agente.
func (g *gather) said() {
	if g.Issues == nil {
		return
	}
	list, err := g.Issues.LiveProgress(g.ctx, g.p.ID)
	if err != nil {
		g.missing(textos.EnjambreAccesoVistaFuenteDicen.T(g.ctx), err)
		return
	}
	g.view.Said = list
	for _, x := range list {
		if x.Stuck {
			g.stuck(Item{Kind: SaysStuck, ID: x.Agent, Agent: x.Agent, Title: x.Says(), Since: x.StuckSince, Path: g.base + "/enjambre"})
		}
	}
}

// sort pone primero lo que lleva más tiempo (sin fecha, al final) y, en lo atascado, el tronco en rojo y lo que un agente dice
// que lo atasca antes que lo demás.
func (g *gather) sort() {
	byAge := func(a, b Item) int {
		if za, zb := a.Since.IsZero(), b.Since.IsZero(); za != zb {
			if za {
				return 1
			}
			return -1
		}
		return a.Since.Compare(b.Since)
	}
	rank := func(i Item) int {
		switch i.Kind {
		case Red:
			return 0
		case SaysStuck:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(g.view.Waiting, byAge)
	slices.SortStableFunc(g.view.Stuck, func(a, b Item) int { return cmp.Or(cmp.Compare(rank(a), rank(b)), byAge(a, b)) })
}
