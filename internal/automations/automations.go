// Package automations son las automatizaciones sencillas de issues (docs/diseno/AUTOMATIZACIONES.md): reglas por
// proyecto con parejas cerradas de disparo y acción, y los issues que se repiten (repetidos.go). No ejecuta código de nadie: cada acción es una llamada fija de jighub.
// Lo que hace una regla no dispara ninguna regla: la etiqueta que pone va firmada como `bot` y «al etiquetar» no la cuenta.
// Ninguna acción abre ni cierra issues.
// Poner en la cola de agentes (cola.go) pide además que la etiqueta la haya puesto una persona que pueda ordenar la cola.
package automations

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	TriggerLabeled = "labeled"
	TriggerClosed  = "closed"
	TriggerStale   = "stale"
	TriggerOpened  = "opened" // se abre un issue
	TriggerFixed   = "fixed"  // entra un cambio con `fixes` del issue

	ActionAssign = "assign"
	ActionNotify = "notify"
	ActionLabel  = "label"
	ActionQueue  = "queue"
	ActionDue    = "due"
	// ActionUnassign suelta lo parado: quita a los agentes asignados (a las personas no).
	ActionUnassign = "unassign"
)

// Topes.
const (
	MaxRules      = 20  // reglas por proyecto
	MaxStaleDays  = 365 // «sin actividad»
	RuleHourly    = 30  // acciones por hora de una regla
	ProjectHourly = 100 // acciones por hora de todas las reglas de un proyecto
	PreviewShow   = 20  // issues que enseña la vista previa
	PreviewCap    = 1000
	StaleHourly   = batchSize // «parado» se mira cada hora: como mucho un lote

	batchSize    = 20  // issues por regla y pasada
	rulesPerPass = 200 // reglas por pasada
	runsKept     = 90 * 24 * time.Hour
	overlap      = 2 * time.Minute // una transacción que confirma tarde trae una hora anterior a la marca
	staleEvery   = time.Hour
	eventEvery   = 50 * time.Second
)

// Códigos de por qué se apagó una regla sola.
const (
	ReasonOwner    = "permiso"
	ReasonLabel    = "etiqueta"
	ReasonAssignee = "asignado"
	ReasonToken    = "token"
)

// bot firma lo que hace una regla en la línea de tiempo y en los avisos.
var bot = conv.Actor{Kind: "system", Name: "automatización"} // idioma: no

var (
	ErrNotFound  = idioma.NuevoError(textos.EnjambreAgentesReglaNoExiste)
	ErrForbidden = idioma.NuevoError(textos.EnjambreAgentesReglaSinPermiso)
	ErrPair      = idioma.NuevoError(textos.EnjambreAgentesReglaPareja)
	ErrDays      = idioma.NuevoError(textos.EnjambreAgentesReglaDias(MaxStaleDays))
	ErrLabel     = idioma.NuevoError(textos.EnjambreAgentesReglaEtiqueta)
	ErrTooMany   = idioma.NuevoError(textos.EnjambreAgentesReglaTope(MaxRules))
)

// UserError dice si err es algo que puede leer quien pidió la regla.
func UserError(err error) bool {
	for _, e := range []error{ErrNotFound, ErrForbidden, ErrPair, ErrDays, ErrLabel, ErrTooMany, issues.ErrAssignee,
		ErrPersonQueue, ErrRecurringNotFound, ErrSchedule, ErrTemplate, ErrTemplateRequired, ErrTemplateBody, ErrTooManyRecurring, ErrTooManyPicked,
		ErrPlanExtras, ErrQueueFields, ErrMaxOpen, ErrPlanSize, ErrNotNow, issues.ErrPlan, issues.ErrPriority, issues.ErrQueueSkill,
		issues.ErrQueueSize, issues.ErrQueueLevel, issues.ErrQueueFolder, issues.ErrQueueFolders,
		issues.ErrTitle, issues.ErrType, issues.ErrSectionOff, issues.ErrAgentName, conv.ErrTooLong} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// ReasonText explica un código de apagado. En español, para la API; la web usa ReasonTextIn.
func ReasonText(code string) string { return ReasonTextIn(enEspanol, code) }

// ReasonTextIn es ReasonText en el idioma de ctx.
func ReasonTextIn(ctx context.Context, code string) string {
	switch code {
	case ReasonOwner:
		return textos.EnjambreAgentesApagadaPermiso.T(ctx)
	case ReasonLabel:
		return textos.EnjambreAgentesApagadaEtiqueta.T(ctx)
	case ReasonAssignee:
		return textos.EnjambreAgentesApagadaAsignado.T(ctx)
	case ReasonToken:
		return textos.EnjambreAgentesApagadaToken.T(ctx)
	case ReasonTemplate:
		return textos.EnjambreAgentesApagadaPlantilla.T(ctx)
	case ReasonContent:
		return textos.EnjambreAgentesApagadaContenido.T(ctx)
	case ReasonLabeler:
		return textos.EnjambreAgentesApagadaQuien.T(ctx)
	case ReasonBlank:
		return textos.EnjambreAgentesApagadaExige.T(ctx)
	}
	return ""
}

// Input es lo que pide quien crea una regla, por nombre.
type Input struct {
	Trigger  string
	Action   string
	Label    string // labeled
	Days     int    // stale y due
	Assignee string // assign
	AddLabel string // label: la etiqueta que pone
	Priority string // queue: alta, normal (por omisión) o baja
}

// Rule es una regla guardada, con los nombres de lo que señala.
type Rule struct {
	ID             uuid.UUID
	ProjectID      uuid.UUID
	Trigger        string
	Action         string
	LabelID        *uuid.UUID
	Label          string
	Days           int
	AssigneeUserID *uuid.UUID
	Assignee       string // handle, o nombre de un agente sin cuenta
	CreatedBy      *uuid.UUID
	Owner          string // handle de quien responde por ella
	CreatedAt      time.Time
	Enabled        bool
	Reason         string // código de apagado
	Since          time.Time
	SeenUntil      time.Time
	ThrottledAt    *time.Time
	// Hold dice por qué está encendida y aun así no actúa (HoldText); vacío si nada lo impide.
	Hold string

	limit tokenLimit

	AddLabelID *uuid.UUID
	AddLabel   string

	Priority int // queue: -1, 0 o 1
}

// TokenLimited dice si la regla actúa con los límites del token con el que se creó o se encendió.
func (r Rule) TokenLimited() bool { return r.limit.Kind != "" }

// When dice cuándo actúa la regla. En español, para la API; la web usa WhenIn.
func (r Rule) When() string { return r.WhenIn(enEspanol) }

// WhenIn es When en el idioma de ctx.
func (r Rule) WhenIn(ctx context.Context) string {
	switch r.Trigger {
	case TriggerLabeled:
		if r.Label == "" {
			return textos.EnjambreAgentesCuandoEtiquetaPerdida.T(ctx)
		}
		return textos.EnjambreAgentesCuandoEtiqueta.T(ctx, r.Label)
	case TriggerClosed:
		return textos.EnjambreAgentesCuandoCierra.T(ctx)
	case TriggerOpened:
		return textos.EnjambreAgentesCuandoAbre.T(ctx)
	case TriggerFixed:
		return textos.EnjambreAgentesCuandoArregla.T(ctx)
	}
	if r.Days == 1 {
		return textos.EnjambreAgentesCuandoUnDia.T(ctx)
	}
	return textos.EnjambreAgentesCuandoDias.T(ctx, r.Days)
}

// Then dice qué hace. En español, para la API; la web usa ThenIn.
func (r Rule) Then() string { return r.ThenIn(enEspanol) }

// ThenIn es Then en el idioma de ctx.
func (r Rule) ThenIn(ctx context.Context) string {
	switch r.Action {
	case ActionAssign:
		if r.Assignee == "" {
			return textos.EnjambreAgentesAsignarPerdido.T(ctx)
		}
		return textos.EnjambreAgentesAsignarA.T(ctx, r.Assignee)
	case ActionLabel:
		if r.AddLabel == "" {
			return textos.EnjambreAgentesEtiquetaPerdida.T(ctx)
		}
		return textos.EnjambreAgentesEtiquetar.T(ctx, r.AddLabel)
	case ActionQueue:
		switch {
		case r.Priority > 0:
			return textos.EnjambreAgentesEncolarAlta.T(ctx)
		case r.Priority < 0:
			return textos.EnjambreAgentesEncolarBaja.T(ctx)
		}
		return textos.EnjambreAgentesEncolarNormal.T(ctx)
	case ActionDue:
		if r.Days == 1 {
			return textos.EnjambreAgentesPlazoUnDia.T(ctx)
		}
		return textos.EnjambreAgentesPlazoDias.T(ctx, r.Days)
	case ActionUnassign:
		return textos.EnjambreAgentesSoltar.T(ctx)
	}
	return textos.EnjambreAgentesAvisarAsignados.T(ctx)
}

// Service gestiona las reglas y las aplica.
type Service struct {
	pool   *pgxpool.Pool
	q      store.Querier
	authz  *authz.Authorizer
	issues *issues.Service
	labels *labels.Service
	conv   *conv.Service
	reach  *community.Service // hasta dónde llega un agente (community.AgentReach)
	// Now es el reloj (para las pruebas); nil usa time.Now.
	Now func() time.Time
	// Catalog lee las plantillas de issue del proyecto; nil deja las de fábrica.
	Catalog func(ctx context.Context, p store.Project) (issues.Catalog, error)
}

// New crea el servicio.
func New(pool *pgxpool.Pool, q store.Querier, az *authz.Authorizer, iss *issues.Service, lab *labels.Service, cv *conv.Service) *Service {
	return &Service{pool: pool, q: q, authz: az, issues: iss, labels: lab, conv: cv, reach: community.New(pool, q)}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// may pide `project.settings`: es lo que hace falta para mandar en las reglas y lo que se vuelve a mirar en cada pasada.
func (s *Service) may(ctx context.Context, actor authz.Actor, p store.Project) error {
	d, err := s.authz.Decide(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	if err != nil {
		return err
	}
	if !d.Allowed {
		return ErrForbidden
	}
	return nil
}

// reaches es false para un agente cuyo responsable es una organización privada, fuera de ella.
func (s *Service) reaches(ctx context.Context, u store.User, org uuid.UUID) (bool, error) {
	err := s.reach.AgentReach(ctx, u, org)
	if errors.Is(err, community.ErrAgentPrivateOrg) {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) manage(ctx context.Context, actor authz.Actor, cp conv.Project) (store.Project, error) {
	p, err := s.q.GetProjectByID(ctx, cp.ID)
	if err != nil {
		return p, err
	}
	if err := s.may(ctx, actor, p); err != nil {
		return p, err
	}
	if actor.Kind == "agent" {
		u, err := s.q.GetUser(ctx, actor.ID)
		if err != nil {
			return p, err
		}
		if ok, err := s.reaches(ctx, u, p.OrgID); err != nil {
			return p, err
		} else if !ok {
			return p, ErrForbidden
		}
	}
	return p, nil
}

// ruleSelect trae las reglas que existen. Las que movían o archivaban en un tablero siguen guardadas, apagadas
// (migración 20261251000090), pero no se enseñan, ni cuentan para el tope, ni se encienden: a lo que sigue va con AND.
const ruleSelect = `SELECT r.id, r.project_id, r.trigger, r.action, r.label_id, coalesce(l.name, ''), coalesce(r.stale_days, 0),
    r.assignee_user_id, coalesce(u.handle, r.assignee_agent),
    r.created_by, coalesce(c.handle, ''), r.created_at, r.enabled, r.disabled_reason, r.since, r.seen_until, r.throttled_at,
    r.token_kind, r.token_ref, r.token_perms, r.token_projects, r.token_orgs, r.add_label_id, coalesce(al.name, ''), r.queue_priority
FROM automation_rules r
LEFT JOIN labels al ON al.id = r.add_label_id
LEFT JOIN labels l ON l.id = r.label_id
LEFT JOIN users u ON u.id = r.assignee_user_id
LEFT JOIN users c ON c.id = r.created_by
WHERE r.action NOT IN ` + retired

// retired son las acciones que ya no existen.
const retired = `('move', 'archive')`

func scanRule(row pgx.Row) (Rule, error) {
	var r Rule
	err := row.Scan(&r.ID, &r.ProjectID, &r.Trigger, &r.Action, &r.LabelID, &r.Label, &r.Days,
		&r.AssigneeUserID, &r.Assignee,
		&r.CreatedBy, &r.Owner, &r.CreatedAt, &r.Enabled, &r.Reason, &r.Since, &r.SeenUntil, &r.ThrottledAt,
		&r.limit.Kind, &r.limit.Ref, &r.limit.Perms, &r.limit.Projects, &r.limit.Orgs, &r.AddLabelID, &r.AddLabel, &r.Priority)
	return r, err
}

func (s *Service) load(ctx context.Context, project, id uuid.UUID) (Rule, error) {
	r, err := scanRule(s.pool.QueryRow(ctx, ruleSelect+` AND r.project_id = $1 AND r.id = $2`, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// List devuelve las reglas del proyecto.
func (s *Service) List(ctx context.Context, actor authz.Actor, cp conv.Project) ([]Rule, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, ruleSelect+` AND r.project_id = $1 ORDER BY r.created_at, r.id`, cp.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, r := range out {
		if r.Enabled {
			out[i].Hold = ruleHold(p)
		}
	}
	return out, nil
}

// ruleHold es por qué RunDue se salta las reglas del proyecto sin apagarlas; la condición es la de su consulta.
func ruleHold(p store.Project) string {
	switch {
	case p.ArchivedAt.Valid:
		return HoldArchived
	case p.IssuesOff:
		return HoldIssuesOff
	case p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil:
		return HoldUnlinked
	}
	return ""
}

// resolve convierte lo pedido en una regla, comprobando que actor puede pedirlo y que lo que señala existe.
func (s *Service) resolve(ctx context.Context, actor authz.Actor, p store.Project, cp conv.Project, in Input) (Rule, error) {
	r := Rule{ProjectID: p.ID, Trigger: in.Trigger, Action: in.Action}
	if !pair(in.Trigger, in.Action) {
		return r, ErrPair
	}
	if err := s.canDo(ctx, actor, p, in.Action); err != nil {
		return r, err
	}
	switch in.Trigger {
	case TriggerLabeled:
		var err error
		if r.LabelID, r.Label, err = s.labelNamed(ctx, cp, in.Label); err != nil {
			if errors.Is(err, ErrLabel) {
				err = campoerr.Con(err, badLabel)
			}
			return r, err
		}
	case TriggerStale:
		if in.Days < 1 || in.Days > MaxStaleDays {
			return r, ErrDays
		}
		r.Days = in.Days
	}
	switch in.Action {
	case ActionDue:
		if in.Days < 1 || in.Days > MaxStaleDays {
			return r, ErrDays
		}
		r.Days = in.Days
	case ActionQueue:
		var err error
		if r.Priority, err = issues.ParsePriority(in.Priority); err != nil {
			return r, err
		}
	case ActionLabel:
		var err error
		if r.AddLabelID, r.AddLabel, err = s.labelNamed(ctx, cp, in.AddLabel); err != nil {
			if errors.Is(err, ErrLabel) {
				err = campoerr.Con(err, badAddLabel)
			}
			return r, err
		}
	case ActionAssign:
		name := strings.TrimPrefix(strings.TrimSpace(in.Assignee), "@")
		if name == "" {
			return r, campoerr.Con(issues.ErrAssignee, badAssignee)
		}
		if err := s.issues.CheckAssignees(ctx, cp, []string{name}); err != nil {
			return r, assigneeField(err, badAssignee)
		}
		u, err := s.q.AssigneeUser(ctx, name)
		switch {
		case err == nil:
			id := u.ID
			r.AssigneeUserID, r.Assignee = &id, u.Handle
		case errors.Is(err, pgx.ErrNoRows):
			r.Assignee = name
		default:
			return r, err
		}
	}
	return r, nil
}

// pair dice si esa combinación de cuándo y qué hacer existe.
func pair(trigger, action string) bool {
	switch trigger {
	case TriggerLabeled, TriggerOpened, TriggerFixed:
		return action == ActionAssign || action == ActionLabel || action == ActionQueue && trigger == TriggerLabeled ||
			action == ActionDue && trigger != TriggerFixed
	case TriggerClosed:
		return action == ActionAssign || action == ActionLabel
	case TriggerStale:
		return action == ActionNotify || action == ActionUnassign
	}
	return false
}

// labelNamed es la etiqueta del proyecto (o heredada) con ese nombre.
func (s *Service) labelNamed(ctx context.Context, cp conv.Project, name string) (*uuid.UUID, string, error) {
	list, err := s.labels.Effective(ctx, cp)
	if err != nil {
		return nil, "", err
	}
	for _, l := range list {
		if strings.EqualFold(l.Name, strings.TrimSpace(name)) {
			id := l.ID
			return &id, l.Name, nil
		}
	}
	return nil, "", ErrLabel
}

var epoch = time.Unix(0, 0).UTC()

// start es la marca de una regla recién encendida: «sin actividad» mira también lo que ya está parado.
func start(trigger string, now time.Time) time.Time {
	if trigger == TriggerStale {
		return epoch
	}
	return now
}

// Create guarda una regla a nombre de actor.
func (s *Service) Create(ctx context.Context, actor authz.Actor, cp conv.Project, in Input) (Rule, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return Rule{}, err
	}
	r, err := s.resolve(ctx, actor, p, cp, in)
	if err != nil {
		return r, err
	}
	agent := ""
	if r.AssigneeUserID == nil {
		agent = r.Assignee
	}
	limit, err := s.limitOf(ctx, actor)
	if err != nil {
		return r, err
	}
	now := s.now()
	// El cerrojo es por proyecto y dura la transacción: dos altas a la vez no cuentan las dos las mismas 19.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('jighub:automatizaciones:' || current_schema() || ':' || $1::uuid::text, 0))`, p.ID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM automation_rules WHERE project_id = $1 AND action NOT IN `+retired, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxRules {
			return ErrTooMany
		}
		return tx.QueryRow(ctx, `INSERT INTO automation_rules (project_id, trigger, action, label_id, stale_days, assignee_user_id,
    assignee_agent, created_by, since, seen_until, token_kind, token_ref, token_perms, token_projects, token_orgs, add_label_id, queue_priority)
VALUES ($1, $2, $3, $4, nullif($5::int, 0), $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
RETURNING id`, p.ID, r.Trigger, r.Action, r.LabelID, r.Days, r.AssigneeUserID, agent,
			actor.ID, now, start(r.Trigger, now), limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs, r.AddLabelID, r.Priority).Scan(&r.ID)
	})
	if err != nil {
		return r, err
	}
	s.record(ctx, actor, cp, audit.AutomationCreated, r.ID, map[string]any{"cuando": r.Trigger, "hace": r.Action, "con_token": limit.Kind != ""})
	return s.load(ctx, p.ID, r.ID)
}

// SetEnabled pausa o enciende una regla. Encenderla la deja a nombre de actor, que tiene que poder crearla hoy (y con los
// límites del token con el que lo pide, si es un token), y vuelve a contar desde ahora. Dice false si ya estaba así: entonces
// no cambia nada, tampoco a nombre de quién está.
func (s *Service) SetEnabled(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID, on bool) (bool, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return false, err
	}
	r, err := s.load(ctx, p.ID, id)
	if err != nil {
		return false, err
	}
	if r.Enabled == on {
		return false, nil
	}
	if !on {
		tag, err := s.pool.Exec(ctx, `UPDATE automation_rules SET enabled = false, disabled_reason = '' WHERE project_id = $1 AND id = $2 AND enabled`, p.ID, id)
		if err != nil || tag.RowsAffected() == 0 {
			return false, err
		}
		s.record(ctx, actor, cp, audit.AutomationPaused, id, nil)
		return true, nil
	}
	in := Input{Trigger: r.Trigger, Action: r.Action, Label: r.Label, Days: r.Days, Assignee: r.Assignee, AddLabel: r.AddLabel}
	if r.Action == ActionQueue {
		in.Priority = issues.PriorityLabel(r.Priority)
	}
	if _, err := s.resolve(ctx, actor, p, cp, in); err != nil {
		return false, err
	}
	limit, err := s.limitOf(ctx, actor)
	if err != nil {
		return false, err
	}
	now := s.now()
	tag, err := s.pool.Exec(ctx, `UPDATE automation_rules SET enabled = true, disabled_reason = '', created_by = $3, since = $4,
    seen_until = $5, checked_at = NULL, scanned_at = NULL, throttled_at = NULL, token_kind = $6, token_ref = $7, token_perms = $8,
    token_projects = $9, token_orgs = $10 WHERE project_id = $1 AND id = $2 AND NOT enabled`,
		p.ID, id, actor.ID, now, start(r.Trigger, now), limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	s.record(ctx, actor, cp, audit.AutomationEnabled, id, map[string]any{"con_token": limit.Kind != ""})
	return true, nil
}

// Delete borra una regla. Lo que hizo se queda en el registro y sigue contando para los topes.
func (s *Service) Delete(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID) error {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return err
	}
	err = papelera.Delete(ctx, s.pool, actor, papelera.What{Kind: papelera.AutomationRule, ID: id, Org: p.OrgID, Project: p.ID}, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM automation_rules WHERE project_id = $1 AND id = $2`, p.ID, id)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return err
	}
	s.record(ctx, actor, cp, audit.AutomationDeleted, id, nil)
	return nil
}

type ipKey struct{}

// WithIP anota desde dónde llega la petición, para la auditoría.
func WithIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ipKey{}, ip)
}

// record deja el cambio de una regla en la auditoría de la organización.
func (s *Service) record(ctx context.Context, actor authz.Actor, cp conv.Project, action string, rule uuid.UUID, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["proyecto"] = cp.Slug
	ip, _ := ctx.Value(ipKey{}).(string)
	org := cp.OrgID
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &org, Action: action, ResourceKind: "automation", ResourceID: rule.String(), IP: ip,
		Detail: detail}.By(actor))
}

// Match es un issue al que afectaría una regla.
type Match struct {
	Number int
	Title  string
}

// Preview es a qué afectaría una regla antes de guardarla.
type Preview struct {
	Rule   Rule
	Total  int
	Capped bool // hay más de PreviewCap
	Issues []Match
}

// Preview usa la misma consulta que la ejecución. «labeled» enseña los abiertos que hoy llevan la etiqueta; «opened», «fixed» y
// «closed», lo de los últimos 30 días: al guardar, todas ellas solo cuentan lo que pase después.
func (s *Service) Preview(ctx context.Context, actor authz.Actor, cp conv.Project, in Input) (Preview, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return Preview{}, err
	}
	r, err := s.resolve(ctx, actor, p, cp, in)
	if err != nil {
		return Preview{}, err
	}
	now := s.now()
	from, until := epoch, now
	switch r.Trigger {
	case TriggerClosed, TriggerOpened, TriggerFixed:
		from = now.AddDate(0, 0, -30)
	case TriggerStale:
		until = now.AddDate(0, 0, -r.Days)
	}
	found, err := s.candidates(ctx, r, from, until, PreviewCap+1)
	if err != nil {
		return Preview{}, err
	}
	out := Preview{Rule: r, Total: len(found)}
	if out.Total > PreviewCap {
		out.Total, out.Capped = PreviewCap, true
	}
	for _, c := range found[:min(len(found), PreviewShow)] {
		out.Issues = append(out.Issues, Match{Number: c.number, Title: c.title})
	}
	return out, nil
}

// Run es una línea del registro.
type Run struct {
	Rule   uuid.UUID // uuid.Nil: la regla se borró
	Issue  int
	Result string // pending | done | failed
	Code   string
	At     time.Time
}

// Runs devuelve lo último que hicieron las reglas del proyecto, de lo más nuevo a lo más viejo.
func (s *Service) Runs(ctx context.Context, actor authz.Actor, cp conv.Project, limit int) ([]Run, error) {
	if _, err := s.manage(ctx, actor, cp); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT coalesce(rule_id, '00000000-0000-0000-0000-000000000000'::uuid), issue_number, result, code, at FROM automation_runs
WHERE project_id = $1 ORDER BY at DESC, id DESC LIMIT $2`, cp.ID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Run])
}
