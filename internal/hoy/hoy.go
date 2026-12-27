// Package hoy arma el resumen del día de una persona con muchos agentes: qué hicieron, qué se revirtió y qué la espera
// (docs/diseno/RESUMEN-DEL-DIA.md). Lo usan la página «Hoy», la API y el correo diario. Solo cuenta lo ya guardado, con topes,
// y solo de los proyectos que quien llama da por visibles.
package hoy

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/claves"
	"jighub/internal/issues"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

const (
	Window        = 24 * time.Hour
	TopeCambios   = 2000 // land de la ventana que se miran, entre todos los proyectos visibles
	TopeReverts   = 200  // reversiones de la ventana que se miran
	ListMax       = 20   // filas de preguntas y de propuestas
	pendingSample = 500  // avisos sin ver que se miran de cada fuente
)

// Access es lo que quien lee puede ver. Lo decide quien llama: la sesión, el token o el envío del correo.
type Access struct {
	Projects []store.Project                            // los visibles ahora
	Member   func(store.Project) bool                   // las preguntas son de los miembros
	Shows    func(kind string, project *uuid.UUID) bool // los avisos de «Avisos»
	Window   time.Duration                              // cuánto hacia atrás; cero: Window (24 horas)
	// Queue es la cola de «Me toca revisar» de la persona (internal/porrevisar); nil: no se cuenta.
	Queue func(context.Context) (porrevisar.Queue, error)
}

// Review es algo que espera su revisión. Lleva una propuesta (Number), un cambio (Tx) o una aprobación (Approval).
type Review struct {
	Project  string
	Kind     string // los de porrevisar
	Number   int
	Tx       uint64
	Approval string
	Title    string // lo escribió otra persona: solo texto
}

// reviewMax son las filas de la cola que entran en el resumen.
const reviewMax = 10

// Agent es lo que hizo, en la ventana, uno de los nombres con que se trabajó.
type Agent struct {
	Name     string
	Changes  int
	Reverted int
	Projects []string // organización/proyecto
}

// Revert es un cambio tuyo que alguien revirtió en la ventana.
type Revert struct {
	Project string
	Tx      int64 // la reversión
	OfTx    int64 // lo revertido
	Agent   string
	At      time.Time
}

// Question es una pregunta de un agente sin responder: la que espera, o la que venció y con la que siguió.
type Question struct {
	ID      uuid.UUID
	Project string
	Agent   string
	Text    string // lo escribió un agente: se pinta solo como texto
	Blocked bool
	At      time.Time // cuándo preguntó
	// IfNoAnswer y Closed son de las que siguieron sin respuesta: lo que anunció y cuándo venció. No es una aprobación.
	IfNoAnswer string // lo escribió un agente: solo texto
	Closed     time.Time
}

// Proposal es una propuesta abierta tuya o de un agente tuyo.
type Proposal struct {
	Project string
	Number  int
	Title   string
	Author  string
	At      time.Time
}

// Pending son los avisos sin ver de un tipo.
type Pending struct {
	Kind  string
	Count int
}

// Summary es el resumen.
type Summary struct {
	Since, Until time.Time
	Agents       []Agent // por nombre: no se ordena a nadie por cuánto hizo
	Changes      int
	Reverts      []Revert
	Questions    []Question
	// Proceeded son las que vencieron, el agente siguió con lo anunciado y nadie ha mirado (internal/issues/preguntas.go).
	Proceeded []Question
	Proposals []Proposal
	Pending   []Pending
	// Announcements son los anuncios de las organizaciones de las que pidió aviso, publicados en la ventana.
	Announcements     []Announcement
	MoreAnnouncements bool
	// ToReview es lo primero de su cola de revisión y ToReviewTotal cuántas cosas son. Sin lo que solo «puede unir».
	ToReview      []Review
	ToReviewTotal int
	Truncated     bool // hubo más cambios o reversiones de los que se miran
	MoreQuestions bool
	MoreProceeded bool
	MoreProposals bool
	ProjectIDs    []uuid.UUID // los proyectos que el resumen nombra o cuenta
}

// PendingTotal es cuántos avisos sin ver hay.
func (s Summary) PendingTotal() int {
	n := 0
	for _, p := range s.Pending {
		n += p.Count
	}
	return n
}

// Empty dice que no hay nada que contar.
func (s Summary) Empty() bool {
	return s.ToReviewTotal == 0 && s.Changes == 0 && len(s.Reverts) == 0 && len(s.Questions) == 0 && len(s.Proceeded) == 0 && len(s.Proposals) == 0 && len(s.Pending) == 0 && len(s.Announcements) == 0
}

type loader struct {
	q     store.Querier
	byID  map[uuid.UUID]store.Project
	orgs  map[uuid.UUID]string
	named map[uuid.UUID]bool
	err   error // una organización que no se pudo leer: sin su fila, el resumen diría que no hay nada
}

// name es «organización/proyecto», y anota que el resumen lo nombra. Vacío: no sale en la fila; si fue por no poder leer, queda
// en l.err y el resumen entero falla.
func (l *loader) name(ctx context.Context, id uuid.UUID) string {
	p, ok := l.byID[id]
	if !ok {
		return ""
	}
	slug, ok := l.orgs[p.OrgID]
	if !ok {
		o, err := l.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			l.err = fmt.Errorf("resumen del día: organización: %w", err) // idioma: no (va al registro)
			return ""
		}
		slug = o.Slug
		l.orgs[p.OrgID] = slug
	}
	l.named[id] = true
	return slug + "/" + p.Slug
}

// Load arma el resumen de user a la hora now.
func Load(ctx context.Context, q store.Querier, user uuid.UUID, a Access, now time.Time) (Summary, error) {
	window := a.Window
	if window <= 0 {
		window = Window
	}
	out := Summary{Since: now.Add(-window), Until: now}
	l := &loader{q: q, byID: map[uuid.UUID]store.Project{}, orgs: map[uuid.UUID]string{}, named: map[uuid.UUID]bool{}}
	ids := make([]uuid.UUID, 0, len(a.Projects))
	for _, p := range a.Projects {
		l.byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	if len(ids) > 0 {
		if err := l.work(ctx, user, ids, &out); err != nil {
			return out, err
		}
		if err := l.waiting(ctx, user, ids, a, &out); err != nil {
			return out, err
		}
		if err := l.proceeded(ctx, user, ids, a, &out); err != nil {
			return out, err
		}
		if err := l.announcements(ctx, user, ids, &out); err != nil {
			return out, err
		}
	}
	if err := l.pending(ctx, user, a, &out); err != nil {
		return out, err
	}
	if err := l.review(ctx, a, &out); err != nil {
		return out, err
	}
	for id := range l.named {
		out.ProjectIDs = append(out.ProjectIDs, id)
	}
	slices.SortFunc(out.ProjectIDs, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	return out, l.err
}

// work junta lo que hicieron tus agentes y lo que les revirtieron.
func (l *loader) work(ctx context.Context, user uuid.UUID, ids []uuid.UUID, out *Summary) error {
	since := pgtype.Timestamptz{Time: out.Since, Valid: true}
	agents := map[string]*Agent{}
	at := func(name, project string) *Agent {
		g := agents[name]
		if g == nil {
			g = &Agent{Name: name}
			agents[name] = g
		}
		if !slices.Contains(g.Projects, project) {
			g.Projects = append(g.Projects, project)
		}
		return g
	}
	changes, err := l.q.TodayChanges(ctx, store.TodayChangesParams{UserID: user, Projects: ids, Since: since, Tope: TopeCambios})
	if err != nil {
		return fmt.Errorf("resumen del día: cambios: %w", err) // idioma: no (va al registro)
	}
	for _, c := range changes {
		if !c.Mine {
			continue
		}
		if project := l.name(ctx, c.ProjectID); project != "" {
			at(c.Agent, project).Changes++
			out.Changes++
		}
	}
	reverts, err := l.q.TodayReverts(ctx, store.TodayRevertsParams{UserID: user, Projects: ids, Since: since, Tope: TopeReverts})
	if err != nil {
		return fmt.Errorf("resumen del día: reversiones: %w", err) // idioma: no (va al registro)
	}
	for _, r := range reverts {
		if project := l.name(ctx, r.ProjectID); project != "" {
			at(r.Agent, project).Reverted++
			out.Reverts = append(out.Reverts, Revert{Project: project, Tx: r.Tx, OfTx: r.OfTx, Agent: r.Agent, At: r.LandedAt.Time})
		}
	}
	out.Truncated = len(changes) == TopeCambios || len(reverts) == TopeReverts
	for _, g := range agents {
		sort.Strings(g.Projects)
		out.Agents = append(out.Agents, *g)
	}
	sort.Slice(out.Agents, func(i, j int) bool { return out.Agents[i].Name < out.Agents[j].Name })
	return nil
}

// waiting junta las preguntas sin responder y las propuestas abiertas.
func (l *loader) waiting(ctx context.Context, user uuid.UUID, ids []uuid.UUID, a Access, out *Summary) error {
	questions, err := l.q.TodayQuestions(ctx, store.TodayQuestionsParams{UserID: user, Projects: ids, Now: pgtype.Timestamptz{Time: out.Until, Valid: true}, MaxRows: ListMax + 1})
	if err != nil {
		return fmt.Errorf("resumen del día: preguntas: %w", err) // idioma: no (va al registro)
	}
	out.MoreQuestions = len(questions) > ListMax
	member := map[uuid.UUID]bool{}
	for _, x := range questions[:min(len(questions), ListMax)] {
		ok, seen := member[x.ProjectID]
		if !seen {
			p, visible := l.byID[x.ProjectID]
			ok = visible && a.Member != nil && a.Member(p)
			member[x.ProjectID] = ok
		}
		if !ok {
			continue
		}
		if project := l.name(ctx, x.ProjectID); project != "" {
			out.Questions = append(out.Questions, Question{ID: x.ID, Project: project, Agent: x.Agent, Text: claves.Redact(x.Question), Blocked: x.Blocked, At: x.CreatedAt.Time})
		}
	}
	proposals, err := l.q.TodayProposals(ctx, store.TodayProposalsParams{UserID: user, Projects: ids, MaxRows: ListMax + 1})
	if err != nil {
		return fmt.Errorf("resumen del día: propuestas: %w", err) // idioma: no (va al registro)
	}
	out.MoreProposals = len(proposals) > ListMax
	for _, x := range proposals[:min(len(proposals), ListMax)] {
		if project := l.name(ctx, x.ProjectID); project != "" {
			out.Proposals = append(out.Proposals, Proposal{Project: project, Number: int(x.Number), Title: x.Title, Author: x.AuthorName, At: x.UpdatedAt.Time})
		}
	}
	return nil
}

// proceeded junta las preguntas que siguieron sin respuesta y nadie ha mirado, de las mismas personas que las que esperan
// (tus agentes y los de tus organizaciones), aunque vencieran antes de la ventana: se ven hasta que alguien las mira.
func (l *loader) proceeded(ctx context.Context, user uuid.UUID, ids []uuid.UUID, a Access, out *Summary) error {
	since := pgtype.Timestamptz{Time: out.Until.Add(-issues.ProceededShown), Valid: true}
	busy, err := l.q.QuestionProjectsProceeded(ctx, store.QuestionProjectsProceededParams{Projects: ids, Since: since})
	if err != nil {
		return fmt.Errorf("resumen del día: sin respuesta: %w", err) // idioma: no (va al registro)
	}
	var member []uuid.UUID
	for _, id := range busy {
		if p, visible := l.byID[id]; visible && a.Member != nil && a.Member(p) {
			member = append(member, id)
		}
	}
	if len(member) == 0 {
		return nil
	}
	// Sin «manages»: las de otros en proyectos donde gestionas issues están en «Avisos», no en tu resumen.
	rows, err := l.q.QuestionsProceededAcross(ctx, store.QuestionsProceededAcrossParams{UserID: user, Projects: member,
		Manages: []uuid.UUID{}, Since: since, MaxRows: ListMax + 1})
	if err != nil {
		return fmt.Errorf("resumen del día: sin respuesta: %w", err) // idioma: no (va al registro)
	}
	out.MoreProceeded = len(rows) > ListMax
	for _, x := range rows[:min(len(rows), ListMax)] {
		if project := l.name(ctx, x.ProjectID); project != "" {
			out.Proceeded = append(out.Proceeded, Question{ID: x.ID, Project: project, Agent: x.Agent, Text: claves.Redact(x.Question), Blocked: x.Blocked,
				At: x.CreatedAt.Time, IfNoAnswer: claves.Redact(x.Fallback), Closed: x.ClosedAt.Time})
		}
	}
	return nil
}

// review junta lo que espera su revisión, lo que más urge primero.
func (l *loader) review(ctx context.Context, a Access, out *Summary) error {
	if a.Queue == nil {
		return nil
	}
	q, err := a.Queue(ctx)
	if err != nil {
		return fmt.Errorf("resumen del día: cola de revisión: %w", err) // idioma: no (va al registro)
	}
	for _, it := range q.Items {
		if it.Kind == porrevisar.KindFree {
			continue
		}
		project := l.name(ctx, it.Project)
		if project == "" {
			continue
		}
		out.ToReviewTotal++
		if len(out.ToReview) < reviewMax {
			out.ToReview = append(out.ToReview, Review{Project: project, Kind: it.Kind, Number: it.Number, Tx: it.Tx, Approval: it.Approval, Title: it.Title})
		}
	}
	return nil
}

// pending cuenta lo que «Avisos» tiene sin ver, por tipo. Las preguntas ya salen aparte.
func (l *loader) pending(ctx context.Context, user uuid.UUID, a Access, out *Summary) error {
	rows, err := l.q.PendingForBadge(ctx, store.PendingForBadgeParams{UserID: user, Tope: pendingSample})
	if err != nil {
		return fmt.Errorf("resumen del día: avisos: %w", err) // idioma: no (va al registro)
	}
	byKind := map[string]int{}
	for _, r := range rows {
		if r.Kind == "pregunta" || a.Shows == nil || !a.Shows(r.Kind, r.ProjectID) {
			continue
		}
		byKind[r.Kind] += int(r.Total)
		if r.ProjectID != nil {
			l.named[*r.ProjectID] = true
		}
	}
	for k, n := range byKind {
		out.Pending = append(out.Pending, Pending{Kind: k, Count: n})
	}
	sort.Slice(out.Pending, func(i, j int) bool { return out.Pending[i].Kind < out.Pending[j].Kind })
	return nil
}
