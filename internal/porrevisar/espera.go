package porrevisar

// «Todo lo que espera de mí» (docs/diseno/LO-QUE-ESPERA-DE-MI.md): la cola de revisión, sin lo que solo «puedes unir», más las
// preguntas, lo retenido, los guiones por aprobar, los frenos, los intentos agotados y tus agentes que dicen estar atascados. Lo que
// lleva más tiempo parado, primero.
// Lo que no es revisar solo sale a personas y solo si hoy pueden resolverlo; con un token, dentro de su alcance.

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/enclaro"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// Los motivos que solo salen en Waiting.
const (
	KindQuestion  = "pregunta"             // un agente espera tu respuesta
	KindProceeded = "siguio_sin_respuesta" // venció y el agente siguió con lo anunciado: míralo o corrígelo
	KindHeld      = "retenido"             // una reversión o una primera contribución que alguien tiene que decidir
	KindScript    = "guion"                // una tarea que no corre hasta que la apruebes
	KindBrake     = "freno"                // un freno puesto que solo quita una persona
	KindTries     = "intentos"             // un issue de la cola que agotó sus intentos
	KindNoAgent   = "sin_agente"           // un issue de la cola que ningún agente de los que piden puede tomar
	KindCapped    = "pasado"               // un issue de la cola que pasó su tope de tokens declarados o de tiempo
	KindSaysStuck = "atascado"             // un agente por el que respondes dice que está atascado
)

// WaitingKinds son los motivos de Waiting, en el orden de los filtros.
var WaitingKinds = []string{KindApproval, KindDeploy, KindVeto, KindAsked, KindChange, KindSince, KindQuestion, KindProceeded, KindHeld, KindScript, KindBrake, KindTries, KindNoAgent, KindCapped, KindSaysStuck, KindHelpOffer, KindSuggestion, KindReport, KindAppeal}

// maxRaw son las filas que se traen de una fuente antes de mirar permisos.
const maxRaw = 1000

type mayKey struct {
	project uuid.UUID
	act     authz.Action
}

type waiting struct {
	Service
	ctx                   context.Context
	actor                 authz.Actor
	byID                  map[uuid.UUID]store.Project
	ids                   []uuid.UUID
	items                 []Item
	truncated, incomplete bool
	cache                 map[mayKey]bool
}

// Waiting es todo lo que espera por actor entre los proyectos `visible`, que quien llama ya comprobó que puede leer.
func (s Service) Waiting(ctx context.Context, actor authz.Actor, visible []store.Project) (Queue, error) {
	byID, ids := active(visible)
	if len(ids) == 0 || actor.IsAnonymous() {
		return byAge(nil, false), nil
	}
	items, truncated, incomplete, err := s.gather(ctx, actor, byID, ids, false)
	if err != nil {
		return Queue{}, err
	}
	w := &waiting{Service: s, ctx: ctx, actor: actor, byID: byID, ids: ids, items: items, truncated: truncated, incomplete: incomplete,
		cache: map[mayKey]bool{}}
	if actor.IsHuman() {
		for _, source := range []func() error{w.questions, w.proceeded, w.heldPosts, w.heldReverts, w.scripts, w.budgets, w.halts, w.agents, w.tries, w.unmatched, w.capped, w.saysStuck, w.queues} {
			if err := source(); err != nil {
				return Queue{}, err
			}
		}
	}
	out := byAge(w.items, w.truncated)
	out.Incomplete = w.incomplete
	s.signals(ctx, actor, byID, &out)
	return out, nil
}

func (w *waiting) may(id uuid.UUID, act authz.Action) bool {
	k := mayKey{id, act}
	if v, ok := w.cache[k]; ok {
		return v
	}
	p, ok := w.byID[id]
	v := ok && w.Authz.Can(w.ctx, w.actor, act, authz.ProjectRes(p))
	w.cache[k] = v
	return v
}

// noisy son los proyectos que avisaron de algo de ese tipo: solo a esos se les pregunta a jig.
func (w *waiting) noisy(kind notify.Kind) ([]store.Project, error) {
	ids, err := w.Q.ListProjectsWithEventsOfKind(w.ctx, store.ListProjectsWithEventsOfKindParams{ProjectIds: w.ids, Kind: string(kind),
		Since: pgtype.Timestamptz{Time: time.Now().Add(-approvalWindow), Valid: true}, MaxRows: maxApprovalProjects})
	if err != nil {
		return nil, err
	}
	w.truncated = w.truncated || len(ids) == maxApprovalProjects
	out := make([]store.Project, 0, len(ids))
	for _, id := range ids {
		if p, ok := w.byID[id]; ok && p.JigdUnlinkedName == nil {
			out = append(out, p)
		}
	}
	return out, nil
}

// failed anota que jig no contestó; lo que este jig no sabe hacer no es un fallo.
func (w *waiting) failed(what string, p store.Project, err error) {
	var je *jigd.Error
	if errors.Is(err, tasks.ErrNoSupport) || errors.As(err, &je) && (je.Code == jigd.CodeOutdated || je.Code == "Unsupported") {
		return
	}
	slog.WarnContext(w.ctx, "lo que espera: fuente sin leer", "fuente", what, "proyecto", p.Slug, "error", err)
	w.incomplete = true
}

func (w *waiting) add(it Item) {
	it.Title = claves.Redact(it.Title) // lleva preguntas, motivos y líneas que escribieron agentes y personas
	w.items = append(w.items, it)
}

func (w *waiting) questions() error {
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	busy, err := w.Q.QuestionProjectsWaiting(w.ctx, store.QuestionProjectsWaitingParams{Projects: w.ids, Now: now})
	if err != nil {
		return err
	}
	member, manages := w.askable(busy)
	if len(member) == 0 {
		return nil
	}
	rows, err := w.Q.QuestionsWaitingAcross(w.ctx, store.QuestionsWaitingAcrossParams{UserID: w.actor.ID, Projects: member, Manages: manages,
		Now: now, MaxRows: maxEach})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxEach
	for _, r := range rows {
		w.add(Item{Kind: KindQuestion, Project: r.ProjectID, ID: r.ID.String(), Title: r.Question, Author: r.Agent, Since: r.CreatedAt.Time,
			Path: "/preguntas#p-" + r.ID.String()})
	}
	return nil
}

// askable separa, de los proyectos con preguntas, aquellos donde es miembro y, de esos, los que gestiona.
func (w *waiting) askable(busy []uuid.UUID) (member, manages []uuid.UUID) {
	for _, id := range busy {
		p, ok := w.byID[id]
		if !ok || secciones.Off(p, secciones.Issues) || !w.Authz.Member(w.ctx, w.actor, authz.ProjectRes(p)) {
			continue
		}
		member = append(member, id)
		if w.may(id, authz.ProjectLand) {
			manages = append(manages, id)
		}
	}
	return member, manages
}

// proceeded son las preguntas que vencieron y cuyo agente siguió con lo anunciado, sin que nadie lo haya mirado. El título lleva
// lo que preguntó y lo que dijo que haría: texto de un agente.
func (w *waiting) proceeded() error {
	since := pgtype.Timestamptz{Time: time.Now().Add(-issues.ProceededShown), Valid: true}
	busy, err := w.Q.QuestionProjectsProceeded(w.ctx, store.QuestionProjectsProceededParams{Projects: w.ids, Since: since})
	if err != nil {
		return err
	}
	member, manages := w.askable(busy)
	if len(member) == 0 {
		return nil
	}
	rows, err := w.Q.QuestionsProceededAcross(w.ctx, store.QuestionsProceededAcrossParams{UserID: w.actor.ID, Projects: member,
		Manages: manages, Since: since, MaxRows: maxEach})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxEach
	for _, r := range rows {
		w.add(Item{Kind: KindProceeded, Project: r.ProjectID, ID: r.ID.String(), Title: r.Question + " · Siguió con: " + r.Fallback,
			Author: r.Agent, Since: r.ClosedAt.Time, Path: "/preguntas#p-" + r.ID.String()})
	}
	return nil
}

// heldPosts son las primeras contribuciones en espera: las decide una persona que mantiene.
func (w *waiting) heldPosts() error {
	rows, err := w.Q.ListHeldContributionsWaiting(w.ctx, store.ListHeldContributionsWaitingParams{ProjectIds: w.ids, MaxRows: maxRaw})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxRaw
	for _, r := range rows {
		if !w.may(r.ProjectID, authz.ProjectSettings) {
			continue
		}
		title := r.Title
		if title == "" {
			title = "Primer comentario de @" + r.Author + " en espera"
		}
		w.add(Item{Kind: KindHeld, Project: r.ProjectID, ID: r.ID.String(), Title: title, Author: r.Author, Since: r.CreatedAt.Time,
			Path: "/en-espera"})
	}
	return nil
}

// heldReverts son los cambios que el verificador sospecha y no revierte solo.
func (w *waiting) heldReverts() error {
	if w.JD == nil {
		return nil
	}
	projects, err := w.noisy(notify.KindIncident)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if !w.may(p.ID, authz.ProjectLand) {
			continue
		}
		v, err := w.JD.VerifyFull(w.ctx, p.JigdProject)
		if err != nil {
			w.failed("la verificación", p, err)
			continue
		}
		for _, h := range v.Held {
			n := "@" + strconv.FormatUint(h.Tx, 10)
			it := Item{Kind: KindHeld, Project: p.ID, ID: n, Title: n + " sin revertir: decide si se deshace", Author: h.Agent, Path: "/verificacion"}
			if back := enclaro.Volvio(h.RevertedBy, h.BackBy, h.BackPaths, func(s string) string { s, _ = issues.VisibleLine(s); return s }); back != "" {
				it.Title = n + " " + back + ": decide qué hacer"
			}
			if h.TimeMs > 0 {
				it.Since = time.UnixMilli(h.TimeMs)
			}
			w.add(it)
		}
	}
	return nil
}

// scripts son las tareas que no corren hasta que alguien que administra las apruebe.
func (w *waiting) scripts() error {
	if w.Tasks == nil {
		return nil
	}
	projects, err := w.noisy(notify.KindTaskHold)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if !w.may(p.ID, authz.ProjectSettings) {
			continue
		}
		defs, err := tasks.Load(w.ctx, w.Tasks.Jig, p.JigdProject, 0)
		if err != nil {
			w.failed("las tareas", p, err)
			continue
		}
		events, err := w.Q.ListLastEventsBySubject(w.ctx, store.ListLastEventsBySubjectParams{ProjectID: p.ID, Kind: string(notify.KindTaskHold)})
		if err != nil {
			return err
		}
		since := map[string]time.Time{}
		for _, e := range events {
			since[e.Subject] = e.Since.Time
		}
		for _, d := range defs.Tasks {
			if d.Problem != "" {
				continue
			}
			hold, err := w.Tasks.Clearance(w.ctx, p, d, defs.Tx)
			if err != nil {
				w.failed("las tareas", p, err)
				break
			}
			if hold.Waiting() {
				w.add(Item{Kind: KindScript, Project: p.ID, ID: d.Name, Title: hold.Why, Since: since[tasks.HoldSubject(d.Name)], Path: "/tareas"})
			}
		}
	}
	return nil
}

func (w *waiting) budgets() error {
	rows, err := w.Q.ListStoppedBudgets(w.ctx, store.ListStoppedBudgetsParams{ProjectIds: w.ids, MaxRows: maxRaw})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxRaw
	for _, r := range rows {
		if !w.may(r.ProjectID, authz.ProjectSettings) {
			continue
		}
		who := "El proyecto"
		if r.Handle != "" {
			who = "@" + r.Handle
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: r.ID.String(), Author: r.Handle, Since: r.StoppedAt.Time, Path: "/gasto",
			Title: who + " está frenado: llegó a su presupuesto de " + presupuesto.Count(r.Tokens) + " tokens " + presupuesto.PeriodName(r.Period)})
	}
	return nil
}

// halts son los enjambres parados (internal/parada).
func (w *waiting) halts() error {
	rows, err := w.Q.ListProjectHalts(w.ctx, w.ids)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !w.may(r.ProjectID, authz.ProjectSettings) {
			continue
		}
		title := "El enjambre está parado"
		if r.Reason != "" {
			title += ": " + r.Reason
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: "parada", Title: title, Since: r.HaltedAt.Time, Path: "/enjambre"})
	}
	// Los agentes a los que la cola no da tareas por reversiones: quien puede habilitarlos.
	cut, err := w.Q.BreakerStopsIn(w.ctx, w.ids)
	if err != nil {
		return err
	}
	for _, r := range cut {
		if !w.may(r.ProjectID, authz.ProjectSettings) {
			continue
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: "cortacircuitos " + r.Agent, Author: r.Agent, Since: r.StoppedAt.Time, Path: "/issues/cola",
			Title: "La cola no le da tareas a " + r.Agent + ": le revirtieron demasiados cambios"})
	}
	// Y los repartos pausados: olvidado, los agentes se quedan sin trabajo.
	paused, err := w.Q.QueuePausedIn(w.ctx, w.ids)
	if err != nil {
		return err
	}
	for _, r := range paused {
		if !w.may(r.ProjectID, authz.ProjectLand) {
			continue
		}
		title := "El reparto de la cola está pausado"
		if r.PauseReason != "" {
			title += ": " + r.PauseReason
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: "reparto", Title: title, Since: r.PausedAt.Time, Path: "/issues/cola"})
	}
	return nil
}

// agents son los agentes en pausa, parados o detenidos por un tope que actor puede soltar: los suyos y los de sus organizaciones.
func (w *waiting) agents() error {
	if w.actor.Token != nil && !w.Authz.Can(w.ctx, w.actor, authz.AccountSessions, authz.UserRes(w.actor.ID)) {
		return nil
	}
	list, err := w.Q.ListAgentsOfUser(w.ctx, &w.actor.ID)
	if err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range w.ids {
		org := w.byID[id].OrgID
		if seen[org] {
			continue
		}
		seen[org] = true
		role, err := w.Q.GetOrgMemberRole(w.ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: w.actor.ID})
		if err != nil || role != string(authz.RoleOwner) {
			continue
		}
		ofOrg, err := w.Q.ListAgentsOfOrg(w.ctx, &org)
		if err != nil {
			return err
		}
		list = append(list, ofOrg...)
	}
	for _, a := range list {
		if a.DisabledAt.Valid || a.DeletedAt.Valid || w.actor.Token == nil && !w.Authz.Can(w.ctx, w.actor, authz.AgentManage, authz.AgentRes(a)) {
			continue
		}
		brake := func(id, title string, since time.Time) {
			w.add(Item{Kind: KindBrake, ID: id + " " + a.Handle, Title: title, Author: a.Handle, Since: since, Path: "/ajustes/agentes/" + a.Handle})
		}
		if a.PausedAt.Valid {
			brake("pausa", "@"+a.Handle+" está en pausa", a.PausedAt.Time)
		}
		if a.HaltedAt.Valid {
			brake("parado", "@"+a.Handle+" está parado", a.HaltedAt.Time)
		}
		if w.Limits == nil {
			continue
		}
		st, err := w.Limits.State(w.ctx, a.ID, a.Handle, w.Limits.Clock())
		if err != nil {
			return err
		}
		if st.Big != nil { // el tope por hora se quita solo; el de un cambio grande espera a una persona
			brake("tope", st.Motivo(), time.Time{})
		}
	}
	return nil
}

// saysStuck son los agentes por los que actor responde que dicen estar atascados (docs/diseno/AVANCE-DE-AGENTES.md): una fila
// por agente mientras dure, no por cada vez que lo repite. Es su palabra: el título lo lleva entre comillas.
func (w *waiting) saysStuck() error {
	rows, err := w.Q.ProgressStuckAcross(w.ctx, store.ProgressStuckAcrossParams{Projects: w.ids,
		Now: pgtype.Timestamptz{Time: time.Now(), Valid: true}, MaxRows: maxEach})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxEach
	mine := map[uuid.UUID]bool{}
	for _, r := range rows {
		p, ok := w.byID[r.ProjectID]
		if !ok || !w.Authz.Member(w.ctx, w.actor, authz.ProjectRes(p)) {
			continue
		}
		responds, asked := mine[r.Account]
		if !asked {
			if responds, err = w.respondsFor(r.Account); err != nil {
				return err
			}
			mine[r.Account] = responds
		}
		if !responds {
			continue
		}
		title := "@" + r.Agent + " dice que está atascado"
		if r.Line != "" {
			title += ": «" + r.Line + "»"
		}
		w.add(Item{Kind: KindSaysStuck, Project: r.ProjectID, ID: "atascado " + r.Agent, Title: title, Author: r.Agent, Since: r.StuckSince.Time,
			Path: "/enjambre"})
	}
	return nil
}

// respondsFor dice si actor responde por lo que trabaja con la cuenta account: es la suya, o un agente por el que responde (con
// un token, los agentes piden account.sessions, como sus frenos).
func (w *waiting) respondsFor(account uuid.UUID) (bool, error) {
	if account == w.actor.ID {
		return true, nil
	}
	if w.actor.Token != nil && !w.Authz.Can(w.ctx, w.actor, authz.AccountSessions, authz.UserRes(w.actor.ID)) {
		return false, nil
	}
	u, err := w.Q.GetUser(w.ctx, account)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	case err != nil:
		return false, err
	}
	return w.Authz.RespondsFor(w.ctx, w.actor.ID, u)
}

func (w *waiting) tries() error {
	rows, err := w.Q.ListExhaustedQueue(w.ctx, store.ListExhaustedQueueParams{ProjectIds: w.ids, MaxTries: issues.QueueMaxTries, MaxRows: maxRaw})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxRaw
	for _, r := range rows {
		if !w.may(r.ProjectID, authz.ProjectLand) || secciones.Off(w.byID[r.ProjectID], secciones.Issues) {
			continue
		}
		n := strconv.Itoa(int(r.Number))
		w.add(Item{Kind: KindTries, Project: r.ProjectID, Number: int(r.Number), ID: "cola " + n, Title: r.Title, Since: r.Since.Time,
			Path: "/issues/" + n})
	}
	return nil
}

// capped son los issues de las colas que pasaron su tope: los ve quien las ordena, que es quien puede subirlo o volver a ponerlos.
func (w *waiting) capped() error {
	rows, err := w.Q.QueueCapsOver(w.ctx, store.QueueCapsOverParams{ProjectIds: w.ids, Now: pgtype.Timestamptz{Time: time.Now(), Valid: true}, MaxRows: maxRaw})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == maxRaw
	for _, r := range rows {
		if !w.may(r.ProjectID, authz.ProjectLand) || secciones.Off(w.byID[r.ProjectID], secciones.Issues) {
			continue
		}
		n := strconv.Itoa(int(r.Number))
		w.add(Item{Kind: KindCapped, Project: r.ProjectID, Number: int(r.Number), ID: "tope " + n, Title: r.Title, Since: r.Since.Time,
			Path: "/issues/" + n})
	}
	return nil
}

// unmatched son los issues de las colas que nadie puede tomar: los ve quien las ordena, que es quien puede cambiar lo que piden.
func (w *waiting) unmatched() error {
	queued, err := w.Q.QueueProjectsIn(w.ctx, w.ids)
	if err != nil {
		return err
	}
	for _, id := range queued {
		p, ok := w.byID[id]
		if !ok || secciones.Off(p, secciones.Issues) || !w.may(id, authz.ProjectLand) {
			continue
		}
		items, err := issues.QueueUnmatched(w.ctx, w.Q, issues.QueueAccessFrom(w.Q, w.Authz), id, time.Now())
		if err != nil {
			return err
		}
		for _, i := range items {
			n := strconv.Itoa(i.Number)
			w.add(Item{Kind: KindNoAgent, Project: id, Number: i.Number, ID: "sin agente " + n, Title: i.Title, Since: i.AddedAt,
				Path: "/issues/" + n})
		}
	}
	return nil
}
