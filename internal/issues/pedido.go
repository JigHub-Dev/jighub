package issues

// El pedido por dentro: en una sola lectura, en qué van sus tareas, qué cambios lo hicieron (pedido_cambios.go), quién trabaja,
// el gasto declarado y desde cuándo no se mueve. Solo cuenta lo que quien mira puede ver: los proyectos que lee y, donde es
// miembro (conv.WithMember), además la cola, las preguntas, lo que dicen los agentes y el gasto.
//
// Las tareas son las hojas del árbol (un issue sin sub-issues es su única tarea). Un issue con sub-issues solo cuenta como
// tarea si él mismo está atascado o espera a una persona.

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// En qué va una tarea de un pedido, además de los estados de un plan (StepDone, StepDiscarded, StepDoing, StepPending).
const (
	StepStuck   = "stuck"          // no avanza y no espera a una persona
	StepWaiting = "waiting_person" // no sigue hasta que una persona haga algo
)

// Por qué una tarea está en su estado; vacío si no hace falta decirlo.
const (
	WhyQuestion   = "question"        // hay una pregunta sin contestar
	WhyExhausted  = "exhausted"       // agotó sus intentos en la cola
	WhyChanged    = "changed"         // su texto cambió desde que se puso en la cola
	WhyNotClosed  = "not_closed"      // un cambio dice arreglarla y no pudo cerrarla
	WhySaysStuck  = "says_stuck"      // quien la tiene dice que está atascado
	WhyBlockedOut = "blocked_outside" // la bloquea un issue que no es del pedido
	WhyPaused     = "paused"          // el reparto de la cola está en pausa
	WhyNoAgent    = "no_agent"        // ningún agente de los que piden puede tomarla
	WhyAwaiting   = "awaiting_tests"  // el cambio entró y falta que pasen las pruebas
	WhyBlocked    = "blocked"         // espera a otra tarea del mismo pedido
	WhyConcern    = "concern"         // cerrada, pero un cambio suyo puesto tiene un reparo abierto
	WhyProposal   = "proposal"        // sin empezar, pero hay una propuesta sin unir que dice arreglarla
)

// PedidoTask es una tarea y en qué va. Agent y Line son de la cola y de lo que dicen los agentes: solo para miembros.
type PedidoTask struct {
	PedidoRef
	Title     string
	State     string
	Why       string
	Agent     string
	Line      string
	BlockedBy []PedidoRef // los bloqueadores abiertos que son del pedido
}

// PedidoWorker es alguien que trabaja ahora en el pedido.
type PedidoWorker struct {
	PedidoRef
	Agent string
	Line  string // lo último que dijo, si no caducó: texto ajeno
	Stuck bool
	Since time.Time
}

// PedidoQuestion es una pregunta sin contestar sobre una tarea del pedido.
type PedidoQuestion struct {
	PedidoRef
	Question Question
}

// PedidoCounts son las tareas por estado.
type PedidoCounts struct {
	Total, Done, InProgress, Stuck, Waiting, Pending, Discarded int
}

// pedidoNode es un issue del árbol, sea tarea o grupo, mientras se decide en qué va.
type pedidoNode struct {
	task  PedidoTask
	group bool
	open  bool
}

// Pedido es todo lo que se sabe de un pedido de una vez.
type Pedido struct {
	PedidoChanges
	Member    bool // quien mira es miembro del proyecto del pedido
	Tasks     []PedidoTask
	Working   []PedidoWorker
	Questions []PedidoQuestion
	Proposals []PedidoProposal // abiertas y sin unir (pedido_pendiente.go)
	// Tokens es el gasto declarado con el @N de sus cambios, en los proyectos de los que quien mira es miembro;
	// WithoutTokens, cuántos de esos cambios no declararon nada.
	Tokens        int64
	WithoutTokens int
	LastMovedAt   time.Time

	nodes []pedidoNode
}

// Counts son sus tareas por estado.
func (x Pedido) Counts() PedidoCounts {
	var c PedidoCounts
	for _, t := range x.Tasks {
		c.Total++
		switch t.State {
		case StepDone:
			c.Done++
		case StepDiscarded:
			c.Discarded++
		case StepDoing:
			c.InProgress++
		case StepStuck:
			c.Stuck++
		case StepWaiting:
			c.Waiting++
		default:
			c.Pending++
		}
	}
	return c
}

// Unseen es cuántos cambios quedan por ver.
func (x Pedido) Unseen() int {
	n := 0
	for _, c := range x.Changes {
		if !c.Seen {
			n++
		}
	}
	return n
}

// Concerned dice si algún cambio puesto tiene un reparo abierto.
func (x Pedido) Concerned() bool {
	return slices.ContainsFunc(x.Changes, func(c PedidoChange) bool { return c.Concern && c.Standing() })
}

// Status resume el pedido en una palabra: lo que pide a una persona va delante.
func (x Pedido) Status() string {
	c := x.Counts()
	switch {
	case !x.Root.Open() && (x.Root.CloseReason == NotPlanned || x.Root.CloseReason == Duplicate):
		return StepDiscarded
	case !x.Root.Open() && !x.Concerned():
		return StepDone
	case c.Waiting > 0 || len(x.Questions) > 0 || x.Concerned():
		return StepWaiting
	case c.Stuck > 0:
		return StepStuck
	case c.InProgress > 0 || len(x.Working) > 0:
		return StepDoing
	case c.Total > 0 && c.Done+c.Discarded == c.Total:
		return StepDone
	}
	return StepPending
}

// finish deja en Tasks las hojas y los grupos que piden algo.
func (x *Pedido) finish() {
	x.Tasks = x.Tasks[:0]
	for _, n := range x.nodes {
		if !n.group || n.task.State == StepStuck || n.task.State == StepWaiting {
			x.Tasks = append(x.Tasks, n.task)
		}
	}
}

// taskFacts es lo que decide en qué va una tarea abierta.
type taskFacts struct {
	item      *QueueItem
	question  *Question
	refused   bool // un cambio puesto que dice arreglarla no pudo cerrarla
	awaiting  bool // un cambio puesto que dice arreglarla espera las pruebas
	saysStuck bool
	outside   bool // la bloquea un issue de fuera del pedido
	blocked   bool
	status    string
}

func (f taskFacts) state() (string, string) {
	it := f.item
	free := it == nil || it.Holder == ""
	switch {
	case f.question != nil && (f.question.Blocked || free):
		return StepWaiting, WhyQuestion
	case it != nil && free && it.Changed:
		return StepWaiting, WhyChanged
	case it != nil && free && !it.Awaiting && it.Exhausted():
		return StepWaiting, WhyExhausted
	case f.refused:
		return StepWaiting, WhyNotClosed
	case f.saysStuck:
		return StepStuck, WhySaysStuck
	case f.awaiting || it != nil && it.Awaiting:
		return StepDoing, WhyAwaiting
	case !free:
		return StepDoing, ""
	case f.outside:
		return StepStuck, WhyBlockedOut
	case it != nil && (it.Paused || it.PlanPaused > 0):
		return StepStuck, WhyPaused
	case it != nil && it.Unmatched != "":
		return StepStuck, WhyNoAgent
	case f.status != "" && f.status != "todo":
		return StepDoing, ""
	case f.blocked:
		return StepPending, WhyBlocked
	}
	return StepPending, ""
}

// sameAgent dice si name es holder o un subagente suyo («sesión/subagente»).
func sameAgent(name, holder string) bool {
	root, _, _ := strings.Cut(name, "/")
	return strings.EqualFold(name, holder) || strings.EqualFold(root, holder)
}

// Pedido lee el pedido #number entero. viewer es la cuenta que mira (cero si nadie), para saber qué dio por visto.
func (s *Service) Pedido(ctx context.Context, p conv.Project, number int, viewer uuid.UUID) (Pedido, error) {
	var out Pedido
	changes, err := s.PedidoChanges(ctx, p, number)
	if err != nil {
		return out, err
	}
	out.PedidoChanges, out.Member = changes, conv.IsMember(ctx, p.ID)
	root, tree := changes.Root, changes.Tree

	nodes := tree.Flat()
	refs := []PedidoRef{{ProjectID: p.ID, Number: root.Number}}
	ids := []uuid.UUID{root.ID}
	titles := []string{root.Title}
	open := []bool{root.Open()}
	reasons := []string{root.CloseReason}
	group := []bool{len(tree.Nodes) > 0}
	projects := map[uuid.UUID]conv.Project{p.ID: p}
	for _, n := range nodes {
		refs = append(refs, PedidoRef{ProjectID: n.ProjectID, Project: n.Project, Number: n.Number})
		ids = append(ids, n.ID)
		titles = append(titles, n.Title)
		open = append(open, n.Open())
		reasons = append(reasons, n.CloseReason)
		group = append(group, len(n.Children) > 0)
		if _, had := projects[n.ProjectID]; !had {
			projects[n.ProjectID] = conv.Project{ID: n.ProjectID, OrgID: p.OrgID, OrgSlug: p.OrgSlug, Slug: n.Project}
		}
	}
	byID := make(map[uuid.UUID]PedidoRef, len(ids))
	for k, id := range ids {
		byID[id] = refs[k]
	}
	readable := []uuid.UUID{p.ID}
	for id := range projects {
		if id != p.ID {
			readable = append(readable, id)
		}
	}
	// Un bloqueo de otro proyecto que no está en el árbol solo cuenta si se puede leer.
	away, err := s.crossReadable(ctx, readable)
	if err != nil {
		return out, err
	}
	rows, err := s.q.PedidoIssues(ctx, store.PedidoIssuesParams{Ids: ids, Readable: append(readable, away...)})
	if err != nil {
		return out, err
	}
	facts := make(map[uuid.UUID]store.PedidoIssuesRow, len(rows))
	for _, r := range rows {
		facts[r.ID] = r
	}
	moved := func(t time.Time) {
		if t.After(out.LastMovedAt) {
			out.LastMovedAt = t
		}
	}

	// La cola de un proyecto se lee entera (y antes recoge lo caducado): solo si alguna tarea abierta del pedido está en ella.
	// Un pedido ya terminado, que es lo que más se mira, no la pide.
	inQueue := map[uuid.UUID]bool{}
	for k, ref := range refs {
		if open[k] && facts[ids[k]].Queued {
			inQueue[ref.ProjectID] = true
		}
	}

	type member struct {
		queue     map[int]QueueItem
		questions map[int][]Question
		lines     []AgentLine
	}
	mine := map[uuid.UUID]member{}
	for id, pr := range projects {
		if !conv.IsMember(ctx, id) {
			continue
		}
		m := member{queue: map[int]QueueItem{}, questions: map[int][]Question{}}
		if inQueue[id] {
			list, err := s.Queue(ctx, pr)
			if err != nil {
				return out, err
			}
			for _, it := range list {
				m.queue[it.Number] = it
			}
		}
		asked, err := s.Questions(ctx, pr, "")
		if err != nil {
			return out, err
		}
		for _, q := range asked {
			if q.Issue != 0 {
				m.questions[q.Issue] = append(m.questions[q.Issue], q)
			}
		}
		if m.lines, err = s.LiveProgress(ctx, id); err != nil {
			return out, err
		}
		mine[id] = m
	}

	if out.Proposals, err = s.pedidoPending(ctx, p, refs, projects, out.Changes); err != nil {
		return out, err
	}

	for k, ref := range refs {
		row := facts[ids[k]]
		moved(row.UpdatedAt.Time)
		moved(row.ClosedAt.Time)
		n := pedidoNode{group: group[k], open: open[k], task: PedidoTask{PedidoRef: ref, Title: titles[k]}}
		f := taskFacts{status: row.Status}
		for _, b := range row.Blockers {
			if other, in := byID[b]; in {
				n.task.BlockedBy = append(n.task.BlockedBy, other)
				f.blocked = true
			} else {
				f.outside = true
			}
		}
		at := issueKey{ref.ProjectID, ref.Number}
		concern := false
		for _, c := range out.Changes {
			if c.Standing() {
				concern = concern || c.Concern && slices.Contains(c.Issues, ref)
				f.refused = f.refused || c.fixing[at] == fixRefused
				f.awaiting = f.awaiting || c.fixing[at] == fixPending
			}
		}
		m := mine[ref.ProjectID]
		for _, q := range m.questions[ref.Number] {
			moved(q.CreatedAt)
			moved(q.ClosedAt)
			if q.State != QuestionWaiting {
				continue
			}
			out.Questions = append(out.Questions, PedidoQuestion{PedidoRef: ref, Question: q})
			if f.question == nil || q.Blocked {
				f.question = &q
			}
		}
		if it, in := m.queue[ref.Number]; in {
			f.item = &it
			moved(it.AddedAt)
			moved(it.TakenAt)
			if it.Holder != "" && n.open {
				n.task.Agent = it.Holder
				w := PedidoWorker{PedidoRef: ref, Agent: it.Holder, Since: it.TakenAt}
				for _, l := range m.lines {
					switch {
					case !sameAgent(l.Agent, it.Holder):
						continue
					case strings.EqualFold(l.Agent, it.Holder):
						w.Line, w.Stuck = l.Line, l.Stuck
						n.task.Line = l.Line
					default: // un subagente suyo también trabaja aquí
						out.Working = append(out.Working, PedidoWorker{PedidoRef: ref, Agent: l.Agent, Line: l.Line, Stuck: l.Stuck, Since: l.At})
					}
					f.saysStuck = f.saysStuck || l.Stuck
					moved(l.At)
				}
				out.Working = append(out.Working, w)
			}
		}
		switch {
		case n.open:
			n.task.State, n.task.Why = f.state()
		case reasons[k] == NotPlanned || reasons[k] == Duplicate:
			n.task.State = StepDiscarded
		default:
			n.task.State = StepDone
		}
		// Ni se da por hecho lo que tiene un reparo abierto ni por sin empezar lo que ya se entregó como propuesta.
		switch {
		case concern && n.task.State == StepDone:
			n.task.State, n.task.Why = StepWaiting, WhyConcern
		case n.task.State == StepPending && slices.ContainsFunc(out.Proposals, func(o PedidoProposal) bool { return slices.Contains(o.Tasks, ref) }):
			n.task.State, n.task.Why = StepWaiting, WhyProposal
		}
		out.nodes = append(out.nodes, n)
	}
	out.finish()

	if err := s.pedidoChangeFacts(ctx, &out, viewer, moved); err != nil {
		return out, err
	}
	return out, nil
}

// pedidoChangeFacts pone en los cambios lo visto y suma el gasto declarado.
func (s *Service) pedidoChangeFacts(ctx context.Context, out *Pedido, viewer uuid.UUID, moved func(time.Time)) error {
	byProject := map[uuid.UUID][]int64{}
	for _, c := range out.Changes {
		moved(c.At)
		moved(c.RevertedAt)
		byProject[c.Project.ID] = append(byProject[c.Project.ID], int64(c.Tx))
	}
	if len(out.Changes) == 0 {
		return nil
	}
	if err := s.fillSeen(ctx, viewer, out.Changes); err != nil {
		return err
	}
	tokens := map[costChange]int64{}
	member := map[uuid.UUID]bool{} // cada pregunta lee la base: una por proyecto, no una por cambio
	for id, list := range byProject {
		if member[id] = conv.IsMember(ctx, id); !member[id] {
			continue
		}
		spent, err := s.q.CostSpend(ctx, store.CostSpendParams{ProjectID: id, Txs: list})
		if err != nil {
			return err
		}
		for _, x := range spent {
			tokens[costChange{id, x.ChangeTx}] = x.Tokens
		}
	}
	for k := range out.Changes {
		c := &out.Changes[k]
		if !member[c.Project.ID] {
			continue
		}
		if n := tokens[costChange{c.Project.ID, int64(c.Tx)}]; n > 0 {
			out.Tokens += n
		} else {
			out.WithoutTokens++
		}
	}
	return nil
}

// AddFolders suma quién tiene ahora una carpeta de jig cuya tarea nombra una tarea del pedido, en el proyecto project. Las
// carpetas son de los miembros: a quien no lo es no se le añade nada.
func (x *Pedido) AddFolders(ctx context.Context, project uuid.UUID, slug string, f jigd.Folders) {
	if !conv.IsMember(ctx, project) {
		return
	}
	f.Folders = slices.DeleteFunc(slices.Clone(f.Folders), func(d jigd.Folder) bool { return d.State != "busy" })
	for k := range x.nodes {
		n := &x.nodes[k]
		if n.task.ProjectID != project || !n.open {
			continue
		}
		for _, w := range WorkingOn(f, slug, n.task.Number, nil) {
			if slices.ContainsFunc(x.Working, func(o PedidoWorker) bool {
				return o.PedidoRef == n.task.PedidoRef && strings.EqualFold(o.Agent, w.Agent)
			}) {
				continue
			}
			x.Working = append(x.Working, PedidoWorker{PedidoRef: n.task.PedidoRef, Agent: w.Agent, Since: w.Since})
			if n.task.State == StepPending || n.task.Why == WhyProposal {
				n.task.State, n.task.Why, n.task.Agent = StepDoing, "", w.Agent
			}
		}
	}
	x.finish()
}
