package automations

// Trabajo que el enjambre repite solo (docs/diseno/issues-repetidos.md): una repetición que mete su issue en la cola de
// agentes, o que crea un plan entero. Lo que añade sobre un issue que se repite: quién manda (una persona que hoy pueda ordenar
// la cola), por qué no crea sin apagarse (proyecto parado, congelado, cola llena…), cuántas ejecuciones abiertas tolera y
// «lanzar ahora».

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/parada"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	DefaultMaxOpen = 5  // abiertas a la vez, si no se salta la fecha con la anterior abierta
	MaxMaxOpen     = 10 // lo más que se puede pedir
	maxPlanBytes   = 200 << 10

	// ReasonBlank apaga un plan cuando el proyecto pasa a exigir plantilla: un plan no la lleva.
	ReasonBlank = "exige_plantilla"
)

// Por qué una repetición no crea ahora sin apagarse: al levantarse, crea una (como mucho) y sigue.
const (
	HoldArchived  = "archivado"
	HoldIssuesOff = "issues_apagados"
	HoldUnlinked  = "sin_enlace"
	HoldHalted    = "parado"
	HoldFrozen    = "congelado"
	HoldQueueFull = "cola_llena"
)

var (
	// ErrPersonQueue envuelve ErrForbidden: lo que mete trabajo para el enjambre no lo manda un agente ni quien no ordena la cola.
	ErrPersonQueue error = &forbidden{textos.EnjambreParteRepColaDePersona}
	ErrLaunchHuman error = &forbidden{textos.EnjambreParteRepLanzarDePersonas}
	ErrPlanExtras        = idioma.NuevoError(textos.EnjambreParteRepPlanExtras)
	ErrQueueFields       = idioma.NuevoError(textos.EnjambreParteRepCamposCola)
	ErrMaxOpen           = idioma.NuevoError(textos.EnjambreParteRepTopeAbiertas)
	ErrPlanSize          = idioma.NuevoError(textos.EnjambreParteRepPlanGrande)
	// ErrNotNow es «lanzar ahora» cuando no toca; el mensaje dice por qué.
	ErrNotNow = idioma.NuevoError(textos.EnjambreParteRepAhoraNo)
)

// forbidden es un rechazo que envuelve ErrForbidden y se lee en los dos idiomas.
type forbidden struct{ t idioma.Texto }

func (e *forbidden) Error() string       { return e.t.En(idioma.ES) }
func (e *forbidden) Unwrap() error       { return ErrForbidden }
func (e *forbidden) Texto() idioma.Texto { return e.t }

// notNow es un ErrNotNow con su porqué, que se escribe en el idioma que se pida.
type notNow struct{ why func(context.Context) string }

func (e *notNow) Error() string { return ErrNotNow.Error() + ": " + e.why(enEspanol) }
func (e *notNow) Unwrap() error { return ErrNotNow }

// Message es err en el idioma de ctx; Error() lo da en español, que es lo que lee la API.
func Message(ctx context.Context, err error) string {
	var n *notNow
	if errors.As(err, &n) {
		return idioma.Mensaje(ctx, ErrNotNow) + ": " + n.why(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// HoldText explica por qué una repetición está esperando. Para la API; la web usa HoldTextIn.
func HoldText(code string) string { return HoldTextIn(enEspanol, code) }

// HoldTextIn es HoldText en el idioma de ctx.
func HoldTextIn(ctx context.Context, code string) string {
	switch code {
	case HoldArchived:
		return textos.EnjambreParteRepEsperaArchivado.T(ctx)
	case HoldIssuesOff:
		return textos.EnjambreParteRepEsperaSinIssues.T(ctx)
	case HoldUnlinked:
		return textos.EnjambreParteRepEsperaSinEnlace.T(ctx)
	case HoldHalted:
		return textos.EnjambreParteRepEsperaParado.T(ctx)
	case HoldFrozen:
		return textos.EnjambreParteRepEsperaCongelado.T(ctx)
	case HoldQueueFull:
		return textos.EnjambreParteRepEsperaColaLlena.T(ctx)
	}
	return ""
}

// storedTask es una tarea del plan como se guarda: las etiquetas por identificador, que no cambia al renombrarlas.
type storedTask struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Body      string      `json:"body,omitempty"`
	LabelIDs  []uuid.UUID `json:"label_ids,omitempty"`
	BlockedBy []string    `json:"blocked_by,omitempty"`
	Queue     bool        `json:"queue,omitempty"`
	Priority  string      `json:"priority,omitempty"`
	Needs     []string    `json:"needs,omitempty"`
	Folders   []string    `json:"folders,omitempty"`
	Size      string      `json:"size,omitempty"`
	Level     string      `json:"level,omitempty"`
}

// Work dice si es trabajo para el enjambre: entra en la cola o es un plan.
func (r Recurring) Work() bool { return r.Queue || len(r.stored) > 0 }

// OpenCap es cuántas ejecuciones abiertas tolera antes de saltarse la fecha.
func (r Recurring) OpenCap() int {
	if r.SkipIfOpen {
		return 1
	}
	return r.MaxOpen
}

// queued es cuántos issues mete en la cola cada ejecución.
func (r Recurring) queued() int {
	n := 0
	if r.Queue {
		n++
	}
	for _, t := range r.stored {
		if t.Queue {
			n++
		}
	}
	return n
}

// mayWork pide ser una persona que hoy pueda ordenar la cola del proyecto.
func (s *Service) mayWork(ctx context.Context, actor authz.Actor, p store.Project) error {
	if !actor.IsHuman() {
		return ErrPersonQueue
	}
	err := s.mayOpen(ctx, actor, p, true)
	if errors.Is(err, ErrForbidden) {
		return ErrPersonQueue
	}
	return err
}

// sees dice si actor ve las repeticiones: quien manda en las automatizaciones o quien es del proyecto y puede comentar.
func (s *Service) sees(ctx context.Context, actor authz.Actor, cp conv.Project) (store.Project, error) {
	p, err := s.manage(ctx, actor, cp)
	if !errors.Is(err, ErrForbidden) {
		return p, err
	}
	if !s.authz.Member(ctx, actor, authz.ProjectRes(p)) {
		return p, ErrForbidden
	}
	return p, s.mayOpen(ctx, actor, p, false)
}

// authorize comprueba quién manda en una repetición según lo que hace.
func (s *Service) authorize(ctx context.Context, actor authz.Actor, p store.Project, cp conv.Project, work bool) error {
	if work {
		return s.mayWork(ctx, actor, p)
	}
	_, err := s.manage(ctx, actor, cp)
	return err
}

// own devuelve una repetición a quien puede mandar en ella.
func (s *Service) own(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID) (store.Project, Recurring, error) {
	p, err := s.sees(ctx, actor, cp) // antes de buscarla: quien no ve ninguna no sabe cuáles hay
	if err != nil {
		return p, Recurring{}, err
	}
	r, err := s.loadRecurring(ctx, p.ID, id)
	if err != nil {
		return p, r, err
	}
	return p, r, s.authorize(ctx, actor, p, cp, r.Work())
}

// held dice por qué no crearía ahora, o "" si puede.
func (s *Service) held(ctx context.Context, p store.Project, r Recurring) (string, error) {
	switch {
	case p.ArchivedAt.Valid:
		return HoldArchived, nil
	case p.IssuesOff:
		return HoldIssuesOff, nil
	case p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil:
		return HoldUnlinked, nil
	case !r.Work():
		return "", nil
	}
	var stopped *parada.Stopped
	if err := parada.Project(ctx, s.q, p.ID); errors.As(err, &stopped) {
		return HoldHalted, nil
	} else if err != nil {
		return "", err
	}
	var frozen bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM freeze_windows
WHERE project_id = $1 AND trunk = '' AND cancelled_at IS NULL AND starts_at <= $2 AND ends_at > $2)`, p.ID, s.now()).Scan(&frozen); err != nil {
		return "", err
	}
	if frozen {
		return HoldFrozen, nil
	}
	if n := r.queued(); n > 0 {
		limits, err := s.issues.QueueLimits(ctx, conv.Project{ID: p.ID})
		if err != nil {
			return "", err
		}
		have, err := s.q.QueueCount(ctx, p.ID)
		if err != nil {
			return "", err
		}
		if have+int64(n) > int64(limits.Max) {
			return HoldQueueFull, nil
		}
	}
	return "", nil
}

// stillOpen devuelve, de los issues que creó r, los que siguen abiertos (aunque se hayan llevado a otro proyecto). Con la
// anterior abierta basta mirar el último. Un plan sigue abierto mientras lo esté su padre y alguna de sus tareas.
func (s *Service) stillOpen(ctx context.Context, r Recurring) ([]int32, error) {
	var numbers []int32
	if !r.SkipIfOpen {
		numbers = slices.Clone(r.openNumbers)
	}
	if r.LastNumber > 0 && !slices.Contains(numbers, int32(r.LastNumber)) {
		numbers = append(numbers, int32(r.LastNumber))
	}
	if len(numbers) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `WITH RECURSIVE donde (origin, project_id, number) AS (
    SELECT u.n, $2::uuid, u.n FROM unnest($1::int[]) AS u(n)
  UNION
    SELECT d.origin, t.to_project_id, t.to_number FROM issue_transfers t JOIN donde d ON t.from_project_id = d.project_id AND t.from_number = d.number
)
SELECT DISTINCT d.origin FROM donde d JOIN issues i ON i.project_id = d.project_id AND i.number = d.number
WHERE i.state = 'open' AND (NOT $3::boolean
  OR NOT EXISTS (SELECT 1 FROM issue_parents x WHERE x.parent_id = i.id)
  OR EXISTS (SELECT 1 FROM issue_parents x JOIN issues c ON c.id = x.child_id WHERE x.parent_id = i.id AND c.state = 'open'))
ORDER BY 1`, numbers, r.ProjectID, len(r.stored) > 0)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int32])
}

// planLabelNames pone a las tareas de los planes los nombres que hoy tienen sus etiquetas; las que ya no existen se quedan fuera.
func (s *Service) planLabelNames(ctx context.Context, cp conv.Project, list []Recurring) error {
	if !slices.ContainsFunc(list, func(r Recurring) bool { return len(r.stored) > 0 }) {
		return nil
	}
	all, err := s.labels.Effective(ctx, cp)
	if err != nil {
		return err
	}
	names := map[uuid.UUID]string{}
	for _, l := range all {
		names[l.ID] = l.Name
	}
	for i := range list {
		list[i].Plan = nil
		for _, t := range list[i].stored {
			task := issues.PlanTask{ID: t.ID, Title: t.Title, Body: t.Body, BlockedBy: t.BlockedBy, Queue: t.Queue, Priority: t.Priority, Needs: t.Needs,
				Folders: t.Folders, Size: t.Size, Level: t.Level}
			for _, id := range t.LabelIDs {
				if n, ok := names[id]; ok {
					task.Labels = append(task.Labels, n)
				}
			}
			list[i].Plan = append(list[i].Plan, task)
		}
	}
	return nil
}

// resolvePlan comprueba el plan pedido y lo deja como se guarda.
func (s *Service) resolvePlan(ctx context.Context, cp conv.Project, in RecurringInput) ([]storedTask, error) {
	if err := issues.CheckPlan(ctx, issues.PlanInput{Title: in.Title, Body: in.Body, Tasks: in.Plan}); err != nil {
		if errors.Is(err, issues.ErrPlan) {
			err = campoerr.Con(err, badPlan)
		}
		return nil, err
	}
	all, err := s.labels.Effective(ctx, cp)
	if err != nil {
		return nil, err
	}
	ids := map[string]uuid.UUID{}
	for _, l := range all {
		ids[strings.ToLower(l.Name)] = l.ID
	}
	out := make([]storedTask, 0, len(in.Plan))
	for _, t := range in.Plan {
		x := storedTask{ID: t.ID, Title: t.Title, Body: t.Body, BlockedBy: t.BlockedBy, Queue: t.Queue, Priority: t.Priority, Needs: t.Needs,
			Folders: t.Folders, Size: t.Size, Level: t.Level}
		for _, name := range t.Labels {
			id, ok := ids[strings.ToLower(strings.TrimSpace(name))]
			if !ok {
				return nil, campoerr.Con(ErrLabel, badPlanLabels)
			}
			x.LabelIDs = append(x.LabelIDs, id)
		}
		out = append(out, x)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxPlanBytes {
		return nil, ErrPlanSize
	}
	return out, nil
}

// batch es lo que crea una ejecución: un issue o un plan, con lo que hay hoy.
type batch struct {
	issue issues.CreateInput
	plan  *issues.PlanInput
}

// prepare arma la ejecución. Devuelve el código por el que hay que apagar la repetición si ya no se puede armar.
func (s *Service) prepare(ctx context.Context, r Recurring, p store.Project, cp conv.Project) (batch, string, error) {
	var out batch
	if len(r.stored) == 0 {
		in, reason, err := s.compose(ctx, r, p, cp)
		if r.Queue {
			in.Queue = &issues.QueueSpec{Priority: r.Priority, Needs: r.Needs, Folders: r.Folders, Size: r.Size, Level: r.Level}
		}
		out.issue = in
		return out, reason, err
	}
	cat, err := s.Templates(ctx, p)
	if err != nil {
		return out, "", err
	}
	if !cat.BlankEnabled {
		return out, ReasonBlank, nil
	}
	all, err := s.labels.Effective(ctx, cp)
	if err != nil {
		return out, "", err
	}
	names := map[uuid.UUID]string{}
	for _, l := range all {
		names[l.ID] = l.Name
	}
	current := func(ids []uuid.UUID) []string {
		var found []string
		for _, id := range ids {
			if n, ok := names[id]; ok {
				found = append(found, n)
			}
		}
		return found
	}
	plan := issues.PlanInput{Title: r.Title, Body: r.Body, Labels: current(r.LabelIDs)}
	for _, t := range r.stored {
		plan.Tasks = append(plan.Tasks, issues.PlanTask{ID: t.ID, Title: t.Title, Body: t.Body, Labels: current(t.LabelIDs),
			BlockedBy: t.BlockedBy, Queue: t.Queue, Priority: t.Priority, Needs: t.Needs,
			Folders: t.Folders, Size: t.Size, Level: t.Level})
	}
	out.plan = &plan
	return out, "", nil
}

// emit crea la ejecución a nombre de author. lock corre lo primero en la transacción (si falla no se crea nada) y done, en la
// misma, con el número del issue o del padre del plan.
func (s *Service) emit(ctx context.Context, cp conv.Project, author conv.Actor, b batch,
	lock func(context.Context, pgx.Tx) error, done func(context.Context, pgx.Tx, int) error) (int, error) {
	inTx := func(ctx context.Context, f func(pgx.Tx) error) error {
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return errors.New("issues repetidos: sin transacción") // idioma: no (va al registro)
		}
		return f(tx)
	}
	first := func(ctx context.Context, _ store.Querier) error {
		return inTx(ctx, func(tx pgx.Tx) error { return lock(ctx, tx) })
	}
	last := func(ctx context.Context, _ store.Querier, number int) error {
		return inTx(ctx, func(tx pgx.Tx) error { return done(ctx, tx, number) })
	}
	if b.plan != nil {
		b.plan.Lock, b.plan.InTx = first, last
		made, err := s.issues.CreatePlan(ctx, cp, author, *b.plan)
		return made.Parent, err
	}
	b.issue.Lock, b.issue.InTx = first, last
	made, err := s.issues.Create(ctx, cp, author, b.issue)
	return made.Number, err
}

// remember anota el issue creado y los que siguen abiertos.
func remember(id uuid.UUID, open []int32) func(context.Context, pgx.Tx, int) error {
	return func(ctx context.Context, tx pgx.Tx, number int) error {
		numbers := append(slices.Clone(open), int32(number))
		if len(numbers) > MaxMaxOpen {
			numbers = numbers[len(numbers)-MaxMaxOpen:]
		}
		_, err := tx.Exec(ctx, `UPDATE recurring_issues SET last_number = $2, open_numbers = $3 WHERE id = $1`, id, number, numbers)
		return err
	}
}

// LaunchRecurring crea ya lo de una repetición, a nombre de quien lo pide (una persona) y sin mover su horario. Devuelve el
// número del issue o del padre del plan. No amontona ni salta frenos: como una ejecución a su hora.
func (s *Service) LaunchRecurring(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID) (int, error) {
	if !actor.IsHuman() {
		return 0, ErrLaunchHuman
	}
	p, r, err := s.own(ctx, actor, cp, id)
	if err != nil {
		return 0, err
	}
	if err := s.mayOpen(ctx, actor, p, r.Work() || r.picked()); err != nil {
		return 0, err
	}
	u, err := s.q.GetUser(ctx, actor.ID)
	if err != nil {
		return 0, err
	}
	if blocked, err := s.reach.BlockedInProject(ctx, p.ID, u); err != nil {
		return 0, err
	} else if blocked {
		return 0, ErrForbidden
	}
	if code, err := s.held(ctx, p, r); err != nil {
		return 0, err
	} else if code != "" {
		return 0, &notNow{func(ctx context.Context) string { return HoldTextIn(ctx, code) }}
	}
	b, reason, err := s.prepare(ctx, r, p, cp)
	if err != nil {
		return 0, err
	}
	if reason != "" {
		return 0, &notNow{func(ctx context.Context) string { return ReasonTextIn(ctx, reason) }}
	}
	open, err := s.stillOpen(ctx, r)
	if err != nil {
		return 0, err
	}
	if len(open) >= r.OpenCap() {
		last, most := open[len(open)-1], r.OpenCap()
		return 0, &notNow{func(ctx context.Context) string { return textos.EnjambreParteRepSigueAbierto.T(ctx, last, most) }}
	}
	now := s.now()
	number, err := s.emit(ctx, cp, conv.User(u.ID, u.Handle), b, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE recurring_issues SET last_at = $3, skipped_at = NULL, skipped_number = NULL
WHERE id = $1 AND last_at IS NOT DISTINCT FROM $2`, r.ID, r.LastAt, now)
		if err == nil && tag.RowsAffected() == 0 {
			return &notNow{textos.EnjambreParteRepRecienCreada.T}
		}
		return err
	}, remember(r.ID, open))
	if err != nil {
		return 0, err
	}
	s.recordRecurring(ctx, actor, cp, audit.AutomationUpdated, r.ID, map[string]any{"lanzada_a_mano": number})
	return number, nil
}
