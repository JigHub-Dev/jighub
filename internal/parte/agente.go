package parte

// El informe de un agente en un periodo: qué entró, qué le revirtieron y por qué, y qué dejó a medias. Lo leen él y quien
// responde por él, en los proyectos que puedan leer, y los miembros de un proyecto, lo de ese proyecto. Lo que en la web es de
// los miembros (la cola, las preguntas, las aprobaciones, las carpetas y el gasto) pide además ser miembro.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/bitacora"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/mensaje"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
)

// maxRuns es cuántas ejecuciones por estado, y cuántos avisos, se miran de un agente en un proyecto.
const maxRuns = 100

// ErrNoAgent es la respuesta única para un agente que no existe y para uno del que quien pregunta no puede saber nada.
var ErrNoAgent = errors.New("No hay ningún agente con ese nombre del que puedas ver algo.") // idioma: no (la API; la web responde «no encontrado»)

// Folder es una carpeta que el agente sigue teniendo ocupada.
type Folder struct {
	Name, Task string
	Drafts     int // archivos tocados sin entrar
	Since      time.Time
}

// Holding es una tarea de la cola que tiene tomada.
type Holding struct {
	Number             int
	Title              string
	TakenAt, ExpiresAt time.Time
}

// HeldWork es un cambio suyo que no ha entrado o no ha quedado: espera a una persona.
type HeldWork struct {
	Ref, Title, State string
	Since             time.Time
}

// TaskRun es una ejecución de tarea que lanzó y sigue en cola o corriendo.
type TaskRun struct {
	ID          uuid.UUID
	Task, State string
	Since       time.Time
}

// Note es una nota suya para otros agentes que se sigue entregando.
type Note struct {
	ID         uuid.UUID
	Path, Text string // Path "": todo el proyecto
	Pinned     bool   // la fijó una persona
}

// Intent es un aviso suyo de «voy a tocar esta ruta» que sigue vivo. User es la cuenta que lo puso y Agent el nombre que dio.
type Intent struct {
	User        uuid.UUID
	Agent, Path string
	Note        string
	ExpiresAt   time.Time
}

// Proposal es una propuesta suya que sigue abierta.
type Proposal struct {
	Number int
	Title  string
}

// AgentProject es lo de un agente en un proyecto.
type AgentProject struct {
	Name, Path string
	// Row es el proyecto, para quien actúa sobre él (contener).
	Row store.Project

	Landed []Change
	Lands  int
	// Reverted es lo suyo que se deshizo en el periodo.
	Reverted []Revert
	// Red son los incidentes del periodo que tuvieron el tronco en rojo por un cambio suyo.
	Red []Red

	// Lo que dejó a medias.
	Folders   []Folder
	Holding   []Holding
	Held      []HeldWork
	Questions []Question
	Proposals []Proposal
	Failed    []Attempt
	Clashes   []Clash
	Runs      []TaskRun

	// Lo que sigue a su nombre y leen otros agentes.
	Notes   []Note
	Intents []Intent

	Done   []Done
	Tokens int64
	// Tasks son las tareas que terminaron a su nombre en el periodo; Deploys, los despliegues que pidió.
	Tasks   Runs
	Deploys []Deploy
	Missing []string
}

// Half dice cuántas cosas dejó a medias.
func (p AgentProject) Half() int {
	return len(p.Folders) + len(p.Holding) + len(p.Held) + len(p.Questions) + len(p.Proposals) + len(p.Failed) + len(p.Clashes) + len(p.Runs)
}

func (p AgentProject) quiet() bool {
	return p.Lands == 0 && len(p.Reverted)+len(p.Red)+p.Half()+len(p.Done)+len(p.Missing)+len(p.Notes)+len(p.Intents)+len(p.Deploys)+p.Tasks.Count == 0 && p.Tokens == 0
}

// Cut es un freno del cortacircuitos de la cola (internal/issues/cortacircuitos.go) puesto ahora en un proyecto.
type Cut struct {
	Project, Path string // «org/proyecto» y la página de su cola
	issues.BreakerStop
}

// Sentence lo dice entero: en qué cola, por qué cambios y quién lo levanta.
func (c Cut) Sentence(ctx context.Context) string {
	refs := make([]string, len(c.Txs))
	for k, tx := range c.Txs {
		refs[k] = change(tx)
	}
	what := textos.EnjambreAgentesEnHoras.T(ctx, textos.EnjambreAgentesDeshechos.T(ctx, len(c.Txs)), c.Hours, strings.Join(refs, ", "))
	return textos.EnjambreAgentesColaFrenada.T(ctx, c.Project, what, Stamp(c.At))
}

// AgentReport es el informe.
type AgentReport struct {
	Agent  string
	Period Period
	// Cuts son las colas que ahora no le dan tareas por reversiones, sea cual sea el periodo: solo las de los proyectos de
	// los que quien pregunta es miembro, que son quienes ven el freno.
	Cuts []Cut
	// Brakes son sus frenos puestos (parado, en pausa, tope): solo para él, quien responde por él y quien lo gestiona.
	Brakes   []string
	Projects []AgentProject
	Omitted  int // proyectos que no se miraron
	// Timeline es la línea de tiempo del periodo, de lo más viejo a lo más nuevo (linea.go); TimelineNotes, lo que no se
	// puede saber con lo que se guarda; TimelineOmitted, los renglones más viejos que no caben.
	Timeline        []Moment
	TimelineNotes   []string
	TimelineOmitted int
}

// Agent arma el informe del agente handle para actor. ErrNoAgent si no puede saber nada de él.
func (s Sources) Agent(ctx context.Context, actor authz.Actor, handle string, per Period) (AgentReport, error) {
	out := AgentReport{Period: per}
	if actor.IsAnonymous() || actor.Disabled {
		return out, ErrNoAgent
	}
	agent, err := s.reportedAgent(ctx, handle)
	if err != nil {
		return out, err
	}
	out.Agent = agent.Handle
	own := actor.ID == agent.ID
	if !own {
		if own, err = bitacora.Responds(ctx, s.Authz, actor, agent); err != nil {
			return out, err
		}
	}

	ids, err := s.Q.ReportAgentActivity(ctx, store.ReportAgentActivityParams{Agent: agent.ID, Since: stamp(per.Since)})
	if err != nil {
		return out, err
	}
	rank := map[uuid.UUID]int{}
	for _, id := range ids {
		rank[id] = 1
	}
	roles, err := s.Q.ResumeProjects(ctx, store.ResumeProjectsParams{Users: []uuid.UUID{agent.ID}, MaxRows: maxFound})
	if err != nil {
		return out, err
	}
	for _, r := range roles {
		if rank[r.ID] == 0 {
			ids = append(ids, r.ID)
		}
	}
	projects, err := s.Authz.VisibleAmong(ctx, actor, ids)
	if err != nil {
		return out, err
	}
	slices.SortFunc(projects, func(a, b store.Project) int { return cmp.Or(rank[b.ID]-rank[a.ID], strings.Compare(a.Slug, b.Slug)) })

	// Los frenos de cuenta: como en el resto de jighub, él, quien responde por él y quien puede gestionarlo.
	manage := own || s.Authz.Can(ctx, actor, authz.AgentManage, authz.AgentRes(agent))
	line := &tlBuild{per: per}
	outsider := false
	orgs := map[uuid.UUID]string{}
	seen := 0
	for _, p := range projects {
		if p.JigdUnlinkedName != nil {
			continue
		}
		member := s.Authz.Member(ctx, actor, authz.ProjectRes(p))
		if !own && !member {
			continue
		}
		if seen++; seen > MaxProjects {
			out.Omitted++
			continue
		}
		slug, ok := orgs[p.OrgID]
		if !ok {
			org, err := s.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return out, err
			}
			slug, orgs[p.OrgID] = org.Slug, org.Slug
		}
		x, err := s.agentProject(ctx, agent, p, slug, per, member)
		if err != nil {
			return out, err
		}
		outsider = outsider || !member
		if member && !secciones.Off(p, secciones.Issues) {
			cuts, err := s.cuts(ctx, agent, p, x.Name)
			if err != nil {
				return out, err
			}
			out.Cuts = append(out.Cuts, cuts...)
		}
		if err := s.tlProject(ctx, line, actor, agent, p, x.Name, member, own, manage); err != nil {
			return out, err
		}
		if !x.quiet() {
			out.Projects = append(out.Projects, x)
		}
	}
	if !own && seen == 0 {
		return out, ErrNoAgent
	}
	if manage {
		out.Brakes = s.brakes(ctx, agent)
		if err := s.tlAccount(ctx, line, agent); err != nil {
			return out, err
		}
	}
	looked := seen > 0
	out.Timeline, out.TimelineOmitted = line.finish(ctx, looked)
	if looked || len(out.Timeline) > 0 {
		out.TimelineNotes = tlNotes(ctx, line, manage, outsider, out.Omitted)
	}
	return out, nil
}

// reportedAgent es el agente que se nombra, con «@» o sin ella; ErrNoAgent si no lo es.
func (s Sources) reportedAgent(ctx context.Context, handle string) (store.User, error) {
	agent, err := s.Q.GetUserByHandle(ctx, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@")))
	if errors.Is(err, pgx.ErrNoRows) {
		return agent, ErrNoAgent
	}
	if err != nil {
		return agent, err
	}
	if agent.Kind != "agent" || agent.DeletedAt.Valid {
		return agent, ErrNoAgent
	}
	return agent, nil
}

// cuts son los frenos del cortacircuitos que alcanzan al agente en un proyecto: por su cuenta o por su nombre, como al pedir
// trabajo.
func (s Sources) cuts(ctx context.Context, agent store.User, p store.Project, name string) ([]Cut, error) {
	rows, err := s.Q.BreakerStopsOpen(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	var out []Cut
	for _, r := range rows {
		if (r.AgentUser == nil || *r.AgentUser != agent.ID) && !strings.EqualFold(r.Agent, agent.Handle) {
			continue
		}
		x := Cut{Project: name, Path: "/" + name + "/issues/cola",
			BreakerStop: issues.BreakerStop{Agent: r.Agent, Account: r.AgentUser, Hours: int(r.Hours), At: r.StoppedAt.Time}}
		for _, tx := range r.Txs {
			x.Txs = append(x.Txs, uint64(tx))
		}
		out = append(out, x)
	}
	return out, nil
}

// brakes son los frenos que el agente tiene puestos.
func (s Sources) brakes(ctx context.Context, agent store.User) []string {
	var out []string
	add := func(what, reason string, at time.Time) {
		t := textos.EnjambreAgentesFrenoDesde.T(ctx, what, Stamp(at))
		if reason != "" {
			t += ": " + reason
		}
		out = append(out, Line(t))
	}
	if agent.HaltedAt.Valid {
		add(textos.EnjambreAgentesFrenoParado.T(ctx), agent.HaltReason, agent.HaltedAt.Time)
	}
	if agent.PausedAt.Valid {
		add(textos.EnjambreAgentesFrenoEnPausa.T(ctx), agent.PauseReason, agent.PausedAt.Time)
	}
	if s.Limits != nil {
		if st, err := s.Limits.State(ctx, agent.ID, agent.Handle, s.Limits.Clock()); err == nil && st.Stopped() {
			out = append(out, st.Motivo())
		}
	}
	return out
}

func (s Sources) agentProject(ctx context.Context, agent store.User, p store.Project, org string, per Period, member bool) (AgentProject, error) {
	name := org + "/" + p.Slug
	g := &one{Sources: s, ctx: ctx, p: p, cp: conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org, Slug: p.Slug}, per: per,
		reverts: map[uint64][]string{}, only: agent.Handle}
	out := AgentProject{Name: name, Path: "/" + name, Row: p}
	since, until := stamp(per.Since), stamp(per.Until)
	mine := func(lane string) bool { return laneOf(lane, agent.Handle) }

	// Sin jig no hay nada a medias que leer: el resto del informe sale igual.
	if member && g.JD != nil {
		g.agentJig(&out, mine)
	}
	n, err := s.Q.ReportAgentCount(ctx, store.ReportAgentCountParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until})
	if err != nil {
		return out, err
	}
	out.Lands = int(n)
	changes, err := s.Q.ReportAgentChanges(ctx, store.ReportAgentChangesParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: maxChanges})
	if err != nil {
		return out, err
	}
	for _, c := range changes {
		out.Landed = append(out.Landed, Change{Tx: uint64(c.Tx), Agent: agent.Handle, Motive: Line(mensaje.Titulo(c.Motive)), At: c.LandedAt.Time})
	}
	reverts, err := s.Q.ReportAgentReverts(ctx, store.ReportAgentRevertsParams{ProjectID: p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: maxReverts})
	if err != nil {
		return out, err
	}
	for _, x := range reverts {
		rv := Revert{Tx: uint64(x.Tx), OfTx: uint64(x.OfTx), Agent: agent.Handle, Motive: Line(mensaje.Titulo(x.Motive)), Why: Line(mensaje.Titulo(x.Why)), At: x.LandedAt.Time}
		for _, t := range g.reverts[rv.Tx] { // las pruebas que fallaron solo se saben siendo miembro
			rv.Tests = append(rv.Tests, Line(t))
		}
		out.Reverted = append(out.Reverted, rv)
	}
	proposals, err := s.Q.ReportAgentProposals(ctx, store.ReportAgentProposalsParams{ProjectID: p.ID, Agent: agent.ID, MaxRows: maxQueue})
	if err != nil {
		return out, err
	}
	for _, x := range proposals {
		out.Proposals = append(out.Proposals, Proposal{Number: int(x.Number), Title: Line(x.Title)})
	}
	if member {
		if err := g.agentData(&out, agent); err != nil {
			return out, err
		}
		if out.Tasks, err = g.taskRuns(&agent.ID); err != nil {
			return out, err
		}
		if out.Deploys, err = g.deploys(&agent.ID); err != nil {
			return out, err
		}
		if err := g.agentLive(&out, agent); err != nil {
			return out, err
		}
	}
	out.Missing = g.out.Missing
	return out, nil
}

// laneOf dice si un nombre de jig es el de esa cuenta: «nombre» o «nombre/subagente».
func laneOf(lane, handle string) bool {
	name, _, _ := strings.Cut(lane, "/")
	return strings.EqualFold(name, handle)
}

// agentJig saca de jig lo que el agente tiene a medias ahora y sus intentos sin salir; mine dice si un nombre de jig es el suyo.
func (g *one) agentJig(out *AgentProject, mine func(string) bool) {
	if f, err := g.JD.Folders(g.ctx, g.p.JigdProject); err != nil {
		g.missing(textos.EnjambreParteCarpetas.T(g.ctx), err)
	} else {
		for _, x := range f.Folders {
			if x.State != "busy" || x.Agent == nil || !mine(*x.Agent) {
				continue
			}
			task := textos.EnjambreAgentesSinTarea.T(g.ctx)
			if x.Subtask != nil && *x.Subtask != "" {
				task = *x.Subtask
			} else if x.Task != nil && *x.Task != "" {
				task = *x.Task
			}
			var since time.Time
			if x.BusySinceMs > 0 {
				since = time.UnixMilli(x.BusySinceMs).UTC()
			}
			out.Folders = append(out.Folders, Folder{Name: x.Folder, Task: Line(task), Drafts: x.DraftTotal, Since: since})
		}
	}

	if list, err := g.JD.Approvals(g.ctx, g.p.JigdProject); err != nil {
		g.missing(textos.EnjambreAgentesAprobaciones.T(g.ctx), err)
	} else {
		others, err := approvals.Others(g.ctx, g.JD, g.p.JigdProject)
		if err != nil {
			g.missing(textos.EnjambreAgentesAprobacionesOtras.T(g.ctx), err)
		}
		held := make([]approvals.Held, 0, len(list)+len(others))
		for _, a := range list {
			held = append(held, approvals.Held{Approval: a})
		}
		for _, h := range append(held, others...) {
			a := h.Approval
			if !mine(a.Agent) {
				continue
			}
			state := textos.EnjambreAgentesEsperaAprobacion.T(g.ctx)
			switch {
			case a.Pending():
			case a.State == "blocked" && a.ReclaimedMs == nil:
				state = textos.EnjambreAgentesAprobadoNoEntro.T(g.ctx)
			default:
				continue
			}
			out.Held = append(out.Held, HeldWork{Ref: approvals.Subject(h.Trunk, a.ID), Title: Line(mensaje.Titulo(a.Motive)), State: state, Since: time.UnixMilli(a.CreatedMs).UTC()})
		}
	}

	if v, err := g.JD.VerifyFull(g.ctx, g.p.JigdProject); err != nil {
		g.missing(textos.EnjambreParteVerificacion.T(g.ctx), err)
	} else {
		g.red(v)
		g.redPeople()
		out.Red = g.out.Red
		for _, h := range v.Held {
			if mine(h.Agent) {
				n := "@" + strconv.FormatUint(h.Tx, 10)
				w := HeldWork{Ref: n, Title: textos.EnjambreAgentesRojoSinRevertir.T(g.ctx), State: textos.EnjambreAgentesRetenidoDeshacer.T(g.ctx),
					Since: time.UnixMilli(h.TimeMs).UTC()}
				if h.RevertedBy != 0 { // como enclaro.Volvio, en el idioma de quien lee
					title := textos.EnjambreAgentesRojoVolvio.T(g.ctx, h.RevertedBy, h.BackBy)
					if len(h.BackPaths) > 0 {
						paths := make([]string, len(h.BackPaths))
						for i, path := range h.BackPaths {
							paths[i] = Line(path)
						}
						title += " (" + strings.Join(paths, ", ") + ")"
					}
					w.Title, w.State = title, textos.EnjambreAgentesRetenidoQueHacer.T(g.ctx)
				}
				out.Held = append(out.Held, w)
			}
		}
	}

	g.clashes(nil)
	out.Clashes = g.out.Clashes
}

// agentLive saca lo que sigue vivo a su nombre y puede estorbar a otros: sus ejecuciones, sus notas y sus avisos de intención.
func (g *one) agentLive(out *AgentProject, agent store.User) error {
	for _, state := range []string{tasks.RunQueued, tasks.RunRunning} {
		runs, err := g.Q.ListTaskRuns(g.ctx, store.ListTaskRunsParams{ProjectID: g.p.ID, State: state, MaxRows: maxRuns})
		if err != nil {
			return err
		}
		for _, x := range runs {
			if x.ActorID != nil && *x.ActorID == agent.ID {
				out.Runs = append(out.Runs, TaskRun{ID: x.ID, Task: Line(x.Task), State: x.State, Since: x.CreatedAt.Time})
			}
		}
	}
	intents, err := g.Q.ReportAgentIntents(g.ctx, store.ReportAgentIntentsParams{ProjectID: g.p.ID, Agent: agent.ID, MaxRows: maxRuns})
	if err != nil {
		return err
	}
	for _, x := range intents {
		out.Intents = append(out.Intents, Intent{User: x.UserID, Agent: x.Agent, Path: x.Path, Note: Line(x.Note), ExpiresAt: x.ExpiresAt.Time})
	}
	if g.Issues == nil || secciones.Off(g.p, secciones.Issues) {
		return nil
	}
	notes, err := g.Issues.SwarmNotes(g.ctx, g.cp, issues.SwarmNoteFilter{})
	if err != nil {
		return err
	}
	for _, n := range notes {
		// Las de su cuenta, y las que escribió con su nombre quien responde por él.
		by := func(id *uuid.UUID) bool { return n.Author != nil && id != nil && *n.Author == *id }
		if by(&agent.ID) || laneOf(n.Agent, agent.Handle) && by(agent.ResponsibleUserID) {
			out.Notes = append(out.Notes, Note{ID: n.ID, Path: n.Path, Text: Line(n.Text), Pinned: n.Pinned})
		}
	}
	return nil
}

// agentData saca de la base lo que es de los miembros: la cola de agentes, sus preguntas y su gasto.
func (g *one) agentData(out *AgentProject, agent store.User) error {
	since, until := stamp(g.per.Since), stamp(g.per.Until)
	tokens, err := g.Q.ReportAgentTokens(g.ctx, store.ReportAgentTokensParams{ProjectID: g.p.ID, Agent: agent.ID, Since: since, Until: until})
	if err != nil {
		return err
	}
	out.Tokens = tokens
	questions, err := g.Q.ReportAgentQuestions(g.ctx, store.ReportAgentQuestionsParams{ProjectID: g.p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: maxQuestions})
	if err != nil {
		return err
	}
	now := time.Now()
	for _, q := range questions {
		out.Questions = append(out.Questions, Question{ID: q.ID, Agent: agent.Handle, Text: Line(q.Question), Blocked: q.Blocked,
			Waiting: q.State == "waiting" && q.ExpiresAt.Time.After(now), At: q.ExpiresAt.Time, IfNoAnswer: Line(q.Fallback),
			Corrected: q.Corrected})
	}
	if secciones.Off(g.p, secciones.Issues) {
		return nil
	}
	holding, err := g.Q.ReportAgentHolding(g.ctx, store.ReportAgentHoldingParams{ProjectID: g.p.ID, Agent: agent.ID, MaxRows: maxQueue})
	if err != nil {
		return err
	}
	for _, h := range holding {
		out.Holding = append(out.Holding, Holding{Number: int(h.Number), Title: Line(h.Title), TakenAt: h.TakenAt.Time, ExpiresAt: h.ExpiresAt.Time})
	}
	done, err := g.Q.ReportAgentDone(g.ctx, store.ReportAgentDoneParams{ProjectID: g.p.ID, Agent: agent.ID, Since: since, Until: until, MaxRows: maxQueue})
	if err != nil {
		return err
	}
	for _, d := range done {
		out.Done = append(out.Done, Done{Number: int(d.Number), Title: Line(d.Title), Agent: agent.Handle, At: d.DoneAt.Time})
	}
	attempts, err := g.Q.ReportQueueAttempts(g.ctx, store.ReportQueueAttemptsParams{ProjectID: g.p.ID, Since: since, Until: until, Agent: agent.Handle, MaxRows: maxQueue})
	if err != nil {
		return err
	}
	for _, a := range attempts {
		out.Failed = append(out.Failed, Attempt{Number: int(a.Number), Title: Line(a.Title), Agent: a.Agent, Outcome: a.Outcome,
			Tried: Line(a.Tried), Why: Line(a.Why), At: a.EndedAt.Time})
	}
	return nil
}
