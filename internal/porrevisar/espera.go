package porrevisar

// «Todo lo que espera de mí» (docs/diseno/LO-QUE-ESPERA-DE-MI.md): la cola de revisión, sin lo que solo «puedes unir», más las
// preguntas, lo retenido, los guiones por aprobar, los frenos, los intentos agotados y tus agentes que dicen estar atascados. Lo que
// lleva más tiempo parado, primero.
// Lo que no es revisar solo sale a personas y solo si hoy pueden resolverlo; con un token, dentro de su alcance.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/db"
	"jighub/internal/enclaro"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/presupuesto"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/topesagente"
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
	o                     Options
	items                 []Item
	truncated, incomplete bool
	skipped               int
	cache                 map[mayKey]bool
}

// Waiting es todo lo que espera por actor entre los proyectos `visible`, que quien llama ya comprobó que puede leer.
func (s Service) Waiting(ctx context.Context, actor authz.Actor, visible []store.Project) (Queue, error) {
	got, err := s.Collect(ctx, actor, visible, Options{})
	if err != nil {
		return Queue{}, err
	}
	byID, _ := active(visible)
	out := byAge(got.Items, got.Truncated)
	out.Incomplete = got.Incomplete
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
		Now: now, MaxRows: w.o.rows()})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == int(w.o.rows())
	for _, r := range rows {
		options := make([]string, len(r.Options))
		for i, o := range r.Options {
			options[i] = claves.Redact(o)
		}
		w.add(Item{Kind: KindQuestion, Project: r.ProjectID, ID: r.ID.String(), Title: r.Question, Author: r.Agent, Since: r.CreatedAt.Time,
			Path: "/preguntas#p-" + r.ID.String(), Detail: &Detail{Issue: int(r.Number), Options: options, Blocked: r.Blocked,
				Expires: r.ExpiresAt.Time, Fallback: claves.Redact(r.Fallback)}})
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
		Manages: manages, Since: since, MaxRows: w.o.rows()})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == int(w.o.rows())
	for _, r := range rows {
		w.add(Item{Kind: KindProceeded, Project: r.ProjectID, ID: r.ID.String(), Title: textos.EsperaTituloSiguio.T(w.ctx, r.Question, r.Fallback),
			Author: r.Agent, Since: r.ClosedAt.Time, Path: "/preguntas#p-" + r.ID.String(), Detail: &Detail{Issue: int(r.Number)}})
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
			title = textos.EsperaTituloPrimero.T(w.ctx, r.Author)
		}
		it := Item{Kind: KindHeld, Project: r.ProjectID, ID: r.ID.String(), Title: title, Author: r.Author, Since: r.CreatedAt.Time,
			Path: "/en-espera"}
		if r.SubjectKind == "proposal" {
			it.About, _ = strconv.Atoi(r.SubjectKey)
		}
		w.add(it)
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
	projects = slices.DeleteFunc(projects, func(p store.Project) bool { return !w.may(p.ID, authz.ProjectLand) })
	var open []openIncident
	for _, a := range askAll(projects, func(p store.Project) (jigd.VerifyFull, error) { return w.JD.VerifyFull(db.Sola(w.ctx), p.JigdProject) }) {
		p, v := a.p, a.v
		if a.err != nil {
			w.failed("la verificación", p, a.err)
			continue
		}
		if w.o.Incidents && v.Incident != nil {
			open = append(open, openIncident{p.ID, v.Incident})
		}
		for _, h := range v.Held {
			n := "@" + strconv.FormatUint(h.Tx, 10)
			it := Item{Kind: KindHeld, Project: p.ID, ID: n, Title: textos.EsperaTituloSinRevertir.T(w.ctx, n), Author: h.Agent, Path: "/verificacion"}
			if back := enclaro.VolvioIn(w.ctx, h.RevertedBy, h.BackBy, h.BackPaths, func(s string) string { s, _ = issues.VisibleLine(s); return s }); back != "" {
				it.Title = textos.EsperaTituloVolvio.T(w.ctx, n, back)
			}
			if h.TimeMs > 0 {
				it.Since = time.UnixMilli(h.TimeMs)
			}
			w.add(it)
		}
	}
	return w.incidents(open)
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
	projects = slices.DeleteFunc(projects, func(p store.Project) bool { return !w.may(p.ID, authz.ProjectSettings) })
	for _, a := range askAll(projects, func(p store.Project) (tasks.Defs, error) {
		return tasks.Load(db.Sola(w.ctx), w.Tasks.Jig, p.JigdProject, 0)
	}) {
		p, defs := a.p, a.v
		if a.err != nil {
			w.failed("las tareas", p, a.err)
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
		who := textos.EsperaElProyecto.T(w.ctx)
		if r.Handle != "" {
			who = "@" + r.Handle
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: r.ID.String(), Author: r.Handle, Since: r.StoppedAt.Time, Path: "/gasto",
			Title: textos.EsperaTituloPresupuesto.T(w.ctx, who, presupuesto.Count(r.Tokens), presupuesto.PeriodNameIn(w.ctx, r.Period))})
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
		title := textos.EsperaTituloParada.T(w.ctx)
		if r.Reason != "" {
			title += ": " + r.Reason
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: "parada", Title: title, Since: r.HaltedAt.Time, Path: "/enjambre"})
	}
	return nil
}

// cut son los agentes a los que la cola no da tareas por reversiones: los ve quien puede habilitarlos.
func (w *waiting) cut() error {
	cut, err := w.Q.BreakerStopsIn(w.ctx, w.ids)
	if err != nil {
		return err
	}
	for _, r := range cut {
		if !w.may(r.ProjectID, authz.ProjectSettings) {
			continue
		}
		w.add(Item{Kind: KindBrake, Project: r.ProjectID, ID: "cortacircuitos " + r.Agent, Author: r.Agent, Since: r.StoppedAt.Time, Path: "/issues/cola",
			Title: textos.EsperaTituloCortacircuitos.T(w.ctx, r.Agent)})
	}
	return nil
}

// paused son los repartos pausados: olvidado, los agentes se quedan sin trabajo.
func (w *waiting) paused() error {
	paused, err := w.Q.QueuePausedIn(w.ctx, w.ids)
	if err != nil {
		return err
	}
	for _, r := range paused {
		if !w.may(r.ProjectID, authz.ProjectLand) {
			continue
		}
		title := textos.EsperaTituloReparto.T(w.ctx)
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
	var orgs []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, id := range w.ids {
		if org := w.byID[id].OrgID; !seen[org] {
			seen[org] = true
			orgs = append(orgs, org)
		}
	}
	// Los suyos y los de cada organización no dependen entre sí: van juntos (db.Juntas) y se suman en ese orden.
	found := make([][]store.User, 1+len(orgs))
	reads := []func(context.Context) error{func(ctx context.Context) (err error) {
		found[0], err = w.Q.ListAgentsOfUser(ctx, &w.actor.ID)
		return
	}}
	for i, org := range orgs {
		reads = append(reads, func(ctx context.Context) (err error) {
			role, err := w.Q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org, UserID: w.actor.ID})
			if err != nil || role != string(authz.RoleOwner) {
				return nil
			}
			found[i+1], err = w.Q.ListAgentsOfOrg(ctx, &org)
			return
		})
	}
	if err := db.Juntas(w.ctx, reads...); err != nil {
		return err
	}
	list := slices.Concat(found...)
	capped, err := w.withFileLimit(list)
	if err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(a store.User) bool {
		return a.DisabledAt.Valid || a.DeletedAt.Valid || w.actor.Token == nil && !w.Authz.Can(w.ctx, w.actor, authz.AgentManage, authz.AgentRes(a))
	})
	// El estado de los que tienen tope, todos a la vez.
	states, failed := make([]topesagente.State, len(list)), make([]error, len(list))
	var asks []func(context.Context) error
	for i, a := range list {
		if w.Limits != nil && capped[a.ID] {
			asks = append(asks, func(ctx context.Context) error {
				states[i], failed[i] = w.Limits.State(ctx, a.ID, a.Handle, w.Limits.Clock())
				return nil
			})
		}
	}
	_ = db.Juntas(w.ctx, asks...) // cada error se mira abajo, en el orden de la lista
	for i, a := range list {
		brake := func(id, title string, since time.Time) {
			w.add(Item{Kind: KindBrake, ID: id + " " + a.Handle, Title: title, Author: a.Handle, Since: since, Path: "/ajustes/agentes/" + a.Handle})
		}
		if a.PausedAt.Valid {
			brake("pausa", textos.EsperaTituloPausa.T(w.ctx, a.Handle), a.PausedAt.Time)
		}
		if a.HaltedAt.Valid {
			brake("parado", textos.EsperaTituloParado.T(w.ctx, a.Handle), a.HaltedAt.Time)
		}
		if w.Limits == nil || !capped[a.ID] {
			continue
		}
		st := states[i]
		if failed[i] != nil {
			return failed[i]
		}
		if st.Big != nil { // el tope por hora se quita solo; el de un cambio grande espera a una persona
			brake("tope", st.MotivoPara(w.ctx), time.Time{})
		}
	}
	return nil
}

// withFileLimit son los agentes de list con tope de archivos, preguntados de una vez.
func (w *waiting) withFileLimit(list []store.User) (map[uuid.UUID]bool, error) {
	if w.Limits == nil || len(list) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(list))
	for i, a := range list {
		ids[i] = a.ID
	}
	with, err := w.Q.AgentsWithFileLimit(w.ctx, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	for _, id := range with {
		out[id] = true
	}
	return out, nil
}

// saysStuck son los agentes por los que actor responde que dicen estar atascados (docs/diseno/AVANCE-DE-AGENTES.md): una fila
// por agente mientras dure, no por cada vez que lo repite. Es su palabra: el título lo lleva entre comillas.
func (w *waiting) saysStuck() error {
	rows, err := w.Q.ProgressStuckAcross(w.ctx, store.ProgressStuckAcrossParams{Projects: w.ids,
		Now: pgtype.Timestamptz{Time: time.Now(), Valid: true}, MaxRows: w.o.rows()})
	if err != nil {
		return err
	}
	w.truncated = w.truncated || len(rows) == int(w.o.rows())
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
		title := textos.EsperaTituloAtascado.T(w.ctx, r.Agent)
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
	queued, err := w.queuedProjects()
	if err != nil {
		return err
	}
	asked := slices.DeleteFunc(queued, func(id uuid.UUID) bool {
		p, ok := w.byID[id]
		return !ok || secciones.Off(p, secciones.Issues) || !w.may(id, authz.ProjectLand)
	})
	// Cada cola son varias consultas seguidas: las de todos los proyectos van juntas.
	found := make([][]issues.QueueItem, len(asked))
	reads := make([]func(context.Context) error, len(asked))
	now := time.Now()
	for i, id := range asked {
		reads[i] = func(ctx context.Context) (err error) {
			found[i], err = issues.QueueUnmatched(ctx, w.Q, issues.QueueAccessFrom(w.Q, w.Authz), id, now)
			return
		}
	}
	if err := db.Juntas(w.ctx, reads...); err != nil {
		return err
	}
	for k, id := range asked {
		for _, i := range found[k] {
			n := strconv.Itoa(i.Number)
			w.add(Item{Kind: KindNoAgent, Project: id, Number: i.Number, ID: "sin agente " + n, Title: i.Title, Since: i.AddedAt,
				Path: "/issues/" + n})
		}
	}
	return nil
}

// queuedProjects son los proyectos donde mirar si hay algo que nadie toma: todos los que tienen cola o, con Options.Projects,
// los que llevan más con algo libre.
func (w *waiting) queuedProjects() ([]uuid.UUID, error) {
	if w.o.Projects == 0 {
		return w.Q.QueueProjectsIn(w.ctx, w.ids)
	}
	ids, err := w.Q.QueueWaitingProjects(w.ctx, store.QueueWaitingProjectsParams{ProjectIds: w.ids,
		Before: pgtype.Timestamptz{Time: time.Now().Add(-issues.QueueAskGrace), Valid: true}})
	if err != nil {
		return nil, err
	}
	ids = slices.DeleteFunc(ids, func(id uuid.UUID) bool {
		p, ok := w.byID[id]
		return !ok || secciones.Off(p, secciones.Issues) || !w.may(id, authz.ProjectLand)
	})
	if len(ids) > w.o.Projects {
		w.skipped += len(ids) - w.o.Projects
		ids = ids[:w.o.Projects]
	}
	return ids, nil
}
