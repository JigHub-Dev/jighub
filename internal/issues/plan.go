package issues

// Un plan es un issue padre y sus tareas como sub-issues, creados de una vez para repartir un trabajo grande entre muchos
// agentes: las dependencias se dicen con un nombre local de cada tarea y las que se pidan entran en la cola. Entra todo en una
// transacción o no entra nada, y cada issue pasa por los mismos topes que abierto a mano. Guía: docs/diseno/COLA-DE-AGENTES.md,
// «Planes».

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// PlanMaxTasks es cuántas tareas caben en un plan. Con el padre quedan por debajo de los issues por hora de quien es del
// proyecto, y todos entran en una transacción corta.
const PlanMaxTasks = 50

// ErrPlan es un plan mal formado; el mensaje dice qué.
var ErrPlan = idioma.NuevoError(textos.IssuesEPlanNoVale)

var planID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// PlanTask es una tarea del plan. ID es su nombre dentro del lote, el que usan las demás en BlockedBy.
type PlanTask struct {
	ID        string
	Title     string
	Body      string
	Labels    []string // nombres
	BlockedBy []string // ID de otras tareas del plan
	Queue     bool     // entra en la cola de agentes
	Priority  string   // alta, normal o baja; solo con Queue
	Needs     []string // lo que pide saber; sin Queue queda apuntado, como las tres siguientes
	Folders   []string // carpetas que toca
	Size      string   // talla: pequeña, mediana o grande
	Level     string   // nivel mínimo: bajo, medio o alto
}

// PlanInput es el plan entero: el issue padre y sus tareas, en el orden en que quedan y en que se reparten.
type PlanInput struct {
	// Under reparte un issue que ya existe: las tareas cuelgan de él y no se crea padre, así que Title, Body y Labels van
	// vacíos. Sin MilestoneID, las tareas heredan el hito del issue.
	Under       int
	Title       string
	Body        string
	Labels      []string
	MilestoneID *uuid.UUID // del padre y de las tareas
	Tasks       []PlanTask
	// Lock corre en la transacción que crea el plan antes de tomar ningún número: si falla, no se crea ni se cobra nada.
	Lock func(ctx context.Context, q store.Querier) error
	// InTx corre al final de esa transacción, con el número del padre.
	InTx func(ctx context.Context, q store.Querier, parent int) error
}

// Queued dice si alguna tarea pide entrar en la cola.
func (in PlanInput) Queued() bool {
	return slices.ContainsFunc(in.Tasks, func(t PlanTask) bool { return t.Queue })
}

// PlanIssue es la tarea ya creada.
type PlanIssue struct {
	ID     string
	Number int
	Queued bool
}

// Plan es lo que se creó.
type Plan struct {
	Parent int
	Tasks  []PlanIssue
}

// planItem es un issue del plan (el primero, el padre) ya comprobado.
type planItem struct {
	id          string
	in          CreateInput
	title, body string
	opening     conv.Opening
	labels      []labels.Label
	blockedBy   []int // posiciones en el lote
	queue       bool
	priority    int
	needs       []string
	folders     []string
	size, level int
	row         store.Issue
}

func (it *planItem) wrap(err error) error {
	id := it.id
	return &textos.IssuesEDetalle{Causa: err, Frase: func(ctx context.Context) string {
		if id == "" {
			return textos.IssuesEPlanPadre.T(ctx, textos.IssuesEMensaje(ctx, err))
		}
		return textos.IssuesEPlanTarea.T(ctx, id, textos.IssuesEMensaje(ctx, err))
	}}
}

// badPlan es ErrPlan diciendo qué está mal.
func badPlan(why textos.IssuesEFrase) error {
	return &textos.IssuesEDetalle{Causa: ErrPlan, Frase: func(ctx context.Context) string {
		return textos.IssuesEPlanDetalle.T(ctx, textos.IssuesEPlanNoVale.T(ctx), why(ctx))
	}}
}

// planShape comprueba lo que se puede mirar sin la base de datos (tamaño, nombres, dependencias sin ciclos y cola) y devuelve
// los issues del lote con el padre delante.
func planShape(in PlanInput) ([]planItem, error) {
	bad := func(why textos.IssuesEFrase) ([]planItem, error) { return nil, badPlan(why) }
	if len(in.Tasks) == 0 || len(in.Tasks) > PlanMaxTasks {
		return bad(func(ctx context.Context) string { return textos.IssuesEPlanTamano.T(ctx, PlanMaxTasks) })
	}
	if in.Under < 0 || in.Under > 0 && (in.Title != "" || in.Body != "" || len(in.Labels) > 0) {
		return bad(textos.IssuesEPlanSoloTareas.T)
	}
	items := make([]planItem, len(in.Tasks)+1)
	items[0] = planItem{in: CreateInput{Title: in.Title, Body: in.Body}}
	at := map[string]int{}
	for k, t := range in.Tasks {
		if !planID.MatchString(t.ID) {
			return bad(textos.IssuesEPlanID.T)
		}
		if _, twice := at[t.ID]; twice {
			return bad(func(ctx context.Context) string { return textos.IssuesEPlanIDRepetido.T(ctx, t.ID) })
		}
		at[t.ID] = k + 1
		it := planItem{id: t.ID, in: CreateInput{Title: t.Title, Body: t.Body}, queue: t.Queue}
		// Sin queue, lo que pide la tarea queda apuntado (cola_apuntado.go); la prioridad la decide quien la encole.
		var err error
		if t.Queue {
			if it.priority, err = ParsePriority(t.Priority); err != nil {
				return nil, it.wrap(err)
			}
		} else if t.Priority != "" {
			return bad(func(ctx context.Context) string { return textos.IssuesEPlanSinCola.T(ctx, t.ID) })
		}
		if it.needs, err = ParseSkills(t.Needs, QueueNeedsMax); err != nil {
			return nil, it.wrap(err)
		}
		if it.folders, err = ParseFolders(t.Folders, QueueFoldersMax); err != nil {
			return nil, it.wrap(err)
		}
		if it.size, err = ParseSize(t.Size); err != nil {
			return nil, it.wrap(err)
		}
		if it.level, err = ParseLevel(t.Level); err != nil {
			return nil, it.wrap(err)
		}
		items[k+1] = it
	}
	for k, t := range in.Tasks {
		for _, name := range t.BlockedBy {
			b, found := at[name]
			switch {
			case !found:
				return bad(func(ctx context.Context) string { return textos.IssuesEPlanDependeFuera.T(ctx, t.ID, name) })
			case b == k+1:
				return bad(func(ctx context.Context) string { return textos.IssuesEPlanDependeSi.T(ctx, t.ID) })
			}
			if !slices.Contains(items[k+1].blockedBy, b) {
				items[k+1].blockedBy = append(items[k+1].blockedBy, b)
			}
		}
	}
	// Sin ciclos: se van quitando las que ya no esperan a nadie; lo que no se pueda quitar se muerde la cola.
	done := make([]bool, len(items))
	for left, moved := len(in.Tasks), true; left > 0; {
		if !moved {
			var stuck []string
			for k := 1; k < len(items); k++ {
				if !done[k] {
					stuck = append(stuck, "«"+items[k].id+"»")
				}
			}
			return bad(func(ctx context.Context) string { return textos.IssuesEPlanCiclo.T(ctx, strings.Join(stuck, ", ")) })
		}
		moved = false
		for k := 1; k < len(items); k++ {
			if done[k] || slices.ContainsFunc(items[k].blockedBy, func(b int) bool { return !done[b] }) {
				continue
			}
			done[k], moved = true, true
			left--
		}
	}
	return items, nil
}

// planLabels resuelve los nombres. De un grupo exclusivo queda la última, como al ponerlas una a una.
func planLabels(by map[string]labels.Label, names []string) ([]labels.Label, error) {
	var out []labels.Label
	for _, n := range names {
		l, found := by[strings.ToLower(strings.TrimSpace(n))]
		if !found {
			return nil, &textos.IssuesEDetalle{Causa: labels.ErrNotFound, Frase: func(ctx context.Context) string {
				return textos.IssuesEEtqConNombre.T(ctx, textos.IssuesEEtqNoExiste.T(ctx), n)
			}}
		}
		out = slices.DeleteFunc(out, func(o labels.Label) bool {
			return o.ID == l.ID || labels.Group(l.Name) != "" && labels.SameGroup(o.Name, l.Name)
		})
		out = append(out, l)
	}
	return out, nil
}

// CreatePlan crea el issue padre y sus tareas, con su orden, dependencias, etiquetas y sitio en la cola: todo o nada. Quien
// llama ya comprobó project.comment y project.land; a la cola solo mete una persona.
func (s *Service) CreatePlan(ctx context.Context, p conv.Project, actor conv.Actor, in PlanInput) (Plan, error) {
	var out Plan
	items, err := planShape(in)
	if err != nil {
		return out, err
	}
	queued := 0
	for k := range items {
		if items[k].queue {
			queued++
		}
	}
	if queued > 0 && (actor.Kind == "agent" || actor.UserID == nil) {
		return out, ErrQueuePerson
	}
	if dst, err := s.q.ProjectByID(ctx, p.ID); err != nil {
		return out, err
	} else if dst.IssuesOff {
		return out, ErrSectionOff
	}
	if held, err := s.conv.Holds(ctx, p, actor); err != nil {
		return out, err
	} else if held {
		return out, conv.ErrHeldConversion
	}
	// Repartir uno que ya existe: abierto, y sus tareas heredan su hito. La profundidad se mira con el cierre puesto.
	var split Issue
	if in.Under > 0 {
		if split, err = s.Get(ctx, p, in.Under); err != nil {
			return out, err
		}
		if !split.Open() {
			return out, badPlan(func(ctx context.Context) string { return textos.IssuesEPlanCerrado.T(ctx, in.Under) })
		}
		if in.MilestoneID == nil {
			in.MilestoneID = split.MilestoneID
		}
	}
	// first es el primer issue del lote que se crea: al repartir, el padre ya está.
	first := 0
	if in.Under > 0 {
		first = 1
	}
	all, err := s.labels.Effective(ctx, p)
	if err != nil {
		return out, err
	}
	byName := make(map[string]labels.Label, len(all))
	for _, l := range all {
		byName[strings.ToLower(l.Name)] = l
	}
	for k := first; k < len(items); k++ {
		it := &items[k]
		names := in.Labels
		if k > 0 {
			names = in.Tasks[k-1].Labels
		}
		if it.title, err = cleanTitle(it.in.Title); err != nil {
			return out, it.wrap(err)
		}
		if it.opening, err = conv.ReadOpening(ctx, it.in.Body); err != nil {
			return out, it.wrap(err)
		}
		it.body = strings.TrimSpace(it.in.Body)
		if it.labels, err = planLabels(byName, names); err != nil {
			return out, it.wrap(err)
		}
		it.in.Kind, it.in.MilestoneID = "issue", in.MilestoneID
		for _, l := range it.labels {
			it.in.LabelIDs = append(it.in.LabelIDs, l.ID)
		}
	}
	if queued > 0 {
		if err := s.expireQueue(ctx, p); err != nil {
			return out, err
		}
	}
	var notices []func(context.Context)
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		notices = nil
		// El cierre de la cola va lo primero: nadie que lo tenga espera después por el número ni por los cupos de texto.
		if queued > 0 {
			if err := queueRoom(ctx, q, p, queued); err != nil {
				return err
			}
		}
		if in.Lock != nil {
			if err := in.Lock(ctx, q); err != nil {
				return err
			}
		}
		event := func(number int, kind string, data map[string]any) error {
			notify, err := s.conv.RecordEventIn(ctx, q, Subject(p, number), actor, kind, data)
			if err == nil {
				notices = append(notices, notify)
			}
			return err
		}
		if in.Under > 0 {
			// Orden de cerrojos, el de ConvertTask: relaciones del proyecto, fila del padre y después los números.
			if err := q.LockIssueRelations(ctx, p.ID.String()); err != nil {
				return err
			}
			chain, err := q.IssueAncestors(ctx, split.ID)
			if err != nil {
				return err
			}
			if len(chain)+1 > MaxDepth {
				return ErrDepth
			}
			if items[0].row, err = q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: p.ID, Number: int32(in.Under)}); err != nil {
				return err
			}
			if items[0].row.State != "open" {
				return badPlan(func(ctx context.Context) string { return textos.IssuesEPlanCerrado.T(ctx, in.Under) })
			}
		}
		for k := first; k < len(items); k++ {
			it := &items[k]
			if err := s.openRow(ctx, q, p, actor, it.in, it.title, it.in.Kind, it.body, it.opening, &it.row); err != nil {
				return it.wrap(err)
			}
			sub := Subject(p, int(it.row.Number))
			for _, l := range it.labels {
				n, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, AppliedBy: actor.Name})
				if err != nil {
					return err
				}
				if n == 0 {
					continue
				}
				if err := s.conv.ChargeIn(ctx, q, actor, p.ID, conv.WriteLabel, 0); err != nil {
					return it.wrap(err)
				}
				if err := event(int(it.row.Number), "labeled", map[string]any{"label": l.Name, "color": l.Color}); err != nil {
					return err
				}
			}
		}
		// Las relaciones no piden cierre ni buscar ciclos: nadie ve estos issues hasta confirmar y planShape ya los miró.
		parent := items[0].row
		for _, it := range items[1:] {
			if err := q.SetIssueParent(ctx, store.SetIssueParentParams{ChildID: it.row.ID, ParentID: parent.ID, CreatedBy: actor.Name}); err != nil {
				return err
			}
			if err := event(int(it.row.Number), "sub_added", map[string]any{"rel": "parent", "n": int(parent.Number)}); err != nil {
				return err
			}
			if err := event(int(parent.Number), "sub_added", map[string]any{"rel": "child", "n": int(it.row.Number)}); err != nil {
				return err
			}
			for _, b := range it.blockedBy {
				blocker := items[b].row
				if _, err := q.AddIssueBlock(ctx, store.AddIssueBlockParams{BlockerID: blocker.ID, BlockedID: it.row.ID, CreatedBy: actor.Name}); err != nil {
					return err
				}
				if err := event(int(it.row.Number), "dep_added", map[string]any{"rel": "blocked_by", "n": int(blocker.Number)}); err != nil {
					return err
				}
				if err := event(int(blocker.Number), "dep_added", map[string]any{"rel": "blocks", "n": int(it.row.Number)}); err != nil {
					return err
				}
			}
			if it.queue {
				size, level := int16(it.size), int16(it.level)
				if _, err := q.QueuePut(ctx, store.QueuePutParams{IssueID: it.row.ID, ProjectID: p.ID, Priority: int16(it.priority), AddedBy: actor.UserID, Needs: it.needs,
					Folders: it.folders, Size: &size, Level: &level}); err != nil {
					return err
				}
			} else if err := keepQueueHint(ctx, q, p.ID, it.row.ID, it.needs, it.folders, it.size, it.level); err != nil {
				return err
			}
		}
		if in.InTx != nil {
			return in.InTx(ctx, q, int(parent.Number))
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	for _, notify := range notices {
		notify(ctx)
	}
	for k := range items {
		it := &items[k]
		number := int(it.row.Number)
		if s.OnOpen != nil && k >= first {
			opened := fromRow(it.row)
			opened.Labels = it.labels
			s.OnOpen(ctx, p, actor, opened)
		}
		if k == 0 {
			out.Parent = number
			continue
		}
		out.Tasks = append(out.Tasks, PlanIssue{ID: it.id, Number: number, Queued: it.queue})
		if it.queue {
			s.queueAdded(ctx, p, QueuedWork{Number: number, Priority: it.priority, Needs: it.needs, By: *actor.UserID})
		}
	}
	if s.OnPlanCreated != nil {
		s.OnPlanCreated(ctx, p, actor, out)
	}
	return out, nil
}

// En qué va cada tarea de un plan.
const (
	StepDone      = "done"        // cerrada como resuelta
	StepDiscarded = "discarded"   // cerrada sin hacerla (no se hará o duplicado)
	StepDoing     = "in_progress" // tomada de la cola, esperando las pruebas o movida de «por hacer»
	StepBlocked   = "blocked"     // espera a otro issue abierto
	StepFailed    = "failed"      // agotó sus intentos en la cola y espera a una persona
	StepPending   = "pending"     // sin empezar
)

// PlanStep es una tarea y en qué va. Agent, Queued, Tries y Waiting son de la cola: solo para miembros.
type PlanStep struct {
	Number    int
	Title     string
	State     string
	BlockedBy []int // los bloqueadores abiertos de este proyecto
	Agent     string
	Queued    bool
	Tries     int
	Waiting   string // por qué, en la cola y libre, no se reparte
	// Saved es lo que lleva hecho quien la tiene (solo con la cola). ClosedByTx, el @N de este proyecto que la cerró.
	Saved      WorkState
	ClosedByTx uint64
}

// PlanProgress es el avance de los sub-issues directos de un issue dentro de su proyecto, en su orden.
type PlanProgress struct {
	Total, Done, Doing, Blocked, Failed, Pending, Discarded int
	Steps                                                   []PlanStep
	More                                                    bool // hay más de MaxTreeNodes: las cuentas se quedan cortas
}

func (g *PlanProgress) add(st PlanStep) {
	g.Steps = append(g.Steps, st)
	g.Total++
	switch st.State {
	case StepDone:
		g.Done++
	case StepDiscarded:
		g.Discarded++
	case StepDoing:
		g.Doing++
	case StepBlocked:
		g.Blocked++
	case StepFailed:
		g.Failed++
	default:
		g.Pending++
	}
}

// stepState decide en qué va una tarea abierta. it es su entrada en la cola, si quien mira puede verla.
func stepState(it *QueueItem, blocked bool, status string) string {
	switch {
	case it != nil && (it.Holder != "" || it.Awaiting):
		return StepDoing
	case it != nil && it.Exhausted():
		return StepFailed
	case blocked || it != nil && it.Blocked:
		return StepBlocked
	case status != "" && status != "todo":
		return StepDoing
	}
	return StepPending
}

// Progress dice en qué van los sub-issues de un issue. queue: quien mira es del proyecto y puede ver la cola; sin eso, lo
// tomado y lo fallado se ven como lo demás.
func (s *Service) Progress(ctx context.Context, p conv.Project, number int, queue bool) (PlanProgress, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return PlanProgress{}, err
	}
	return s.progress(ctx, p, i, queue, s.Queue)
}

// ProgressOf es Progress para quien ya leyó el issue y ya devolvió a la cola lo caducado (ExpireIfDue).
func (s *Service) ProgressOf(ctx context.Context, p conv.Project, i Issue, queue bool) (PlanProgress, error) {
	return s.progress(ctx, p, i, queue, s.QueueNow)
}

func (s *Service) progress(ctx context.Context, p conv.Project, i Issue, queue bool,
	listQueue func(context.Context, conv.Project) ([]QueueItem, error)) (PlanProgress, error) {
	var out PlanProgress
	kids, err := s.q.ListPlanChildren(ctx, store.ListPlanChildrenParams{ParentID: i.ID, MaxRows: MaxTreeNodes + 1})
	if err != nil || len(kids) == 0 {
		return out, err
	}
	if len(kids) > MaxTreeNodes {
		kids, out.More = kids[:MaxTreeNodes], true
	}
	queued := map[int]QueueItem{}
	if queue {
		list, err := listQueue(ctx, p)
		if err != nil {
			return out, err
		}
		for _, it := range list {
			queued[it.Number] = it
		}
	}
	for _, k := range kids {
		st := PlanStep{Number: int(k.Number), Title: k.Title}
		var it *QueueItem
		if x, in := queued[st.Number]; in {
			it = &x
			st.Queued, st.Agent, st.Tries, st.Waiting = true, x.Holder, x.Tries, x.Waiting()
			if x.Holder != "" {
				st.Saved = x.Saved
			}
		}
		if k.State != "open" {
			st.State = StepDone
			if k.CloseReason != nil && (*k.CloseReason == NotPlanned || *k.CloseReason == Duplicate) {
				st.State = StepDiscarded
			}
			// Un @N de otro proyecto no vale aquí: es otra numeración.
			if k.ClosedByTx != nil && (k.ClosedByProjectID == nil || *k.ClosedByProjectID == p.ID) {
				st.ClosedByTx = uint64(*k.ClosedByTx)
			}
			out.add(st)
			continue
		}
		for _, n := range k.BlockedBy {
			st.BlockedBy = append(st.BlockedBy, int(n))
		}
		st.State = stepState(it, len(st.BlockedBy) > 0, k.Status)
		out.add(st)
	}
	return out, nil
}

// Numbers son los números de las tareas en ese estado, como «#3, #7».
func (g PlanProgress) Numbers(state string) string {
	var out []string
	for _, st := range g.Steps {
		if st.State == state {
			out = append(out, "#"+strconv.Itoa(st.Number))
		}
	}
	return strings.Join(out, ", ")
}
