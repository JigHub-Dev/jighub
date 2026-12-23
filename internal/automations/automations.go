// Package automations son las automatizaciones sencillas de issues y tableros (docs/diseno/AUTOMATIZACIONES.md): reglas por
// proyecto con parejas cerradas de disparo y acción, y los issues que se repiten (repetidos.go). No ejecuta código de nadie: cada acción es una llamada fija de jighub.
// Lo que hace una regla no dispara ninguna regla: la etiqueta que pone va firmada como `bot` y «al etiquetar» no la cuenta, y
// las reglas propias del tablero no se aplican a lo que hace (boards.WithoutRules). Ninguna acción abre ni cierra issues.
// Poner en la cola de agentes (cola.go) pide además que la etiqueta la haya puesto una persona que pueda ordenar la cola.
package automations

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

const (
	TriggerLabeled = "labeled"
	TriggerClosed  = "closed"
	TriggerStale   = "stale"
	TriggerOpened  = "opened" // se abre un issue
	TriggerFixed   = "fixed"  // entra un cambio con `fixes` del issue

	ActionAssign  = "assign"
	ActionMove    = "move"
	ActionArchive = "archive"
	ActionNotify  = "notify"
	ActionLabel   = "label"
	ActionQueue   = "queue"
	ActionDue     = "due"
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
	ReasonBoard    = "tablero"
	ReasonAssignee = "asignado"
	ReasonToken    = "token"
)

// bot firma lo que hace una regla en la línea de tiempo y en los avisos.
var bot = conv.Actor{Kind: "system", Name: "automatización"}

var (
	ErrNotFound  = errors.New("no existe esa regla")
	ErrForbidden = errors.New("no tienes permiso para esto")
	ErrPair      = errors.New("esa combinación de cuándo y qué hacer no existe")
	ErrDays      = fmt.Errorf("los días van de 1 a %d", MaxStaleDays)
	ErrLabel     = errors.New("no existe esa etiqueta en el proyecto")
	ErrBoard     = errors.New("no existe ese tablero en la organización, o está cerrado")
	ErrColumn    = errors.New("no existe ese campo de selección u opción en el tablero")
	ErrTooMany   = fmt.Errorf("este proyecto ya tiene %d reglas: borra alguna antes", MaxRules)
)

// UserError dice si err es algo que puede leer quien pidió la regla.
func UserError(err error) bool {
	for _, e := range []error{ErrNotFound, ErrForbidden, ErrPair, ErrDays, ErrLabel, ErrBoard, ErrColumn, ErrTooMany, issues.ErrAssignee,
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

// ReasonText explica un código de apagado.
func ReasonText(code string) string {
	switch code {
	case ReasonOwner:
		return "Quien respondía por ella ya no tiene permiso."
	case ReasonLabel:
		return "La etiqueta ya no existe."
	case ReasonBoard:
		return "El tablero, el campo o la opción ya no existen, o el tablero está cerrado."
	case ReasonAssignee:
		return "Ya no se puede asignar a quien decía."
	case ReasonToken:
		return "El token con el que se creó o se encendió se revocó, venció, falta autorizarlo con SSO o ya no alcanza."
	case ReasonTemplate:
		return "La plantilla ya no está en el proyecto."
	case ReasonContent:
		return "El título o el texto ya no caben en un issue."
	case ReasonLabeler:
		return "La etiqueta no la puso una persona que pueda ordenar la cola: ponlo en la cola a mano."
	case ReasonBlank:
		return "El proyecto exige ahora una plantilla para abrir issues, y un plan no la lleva."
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
	Board    int    // move, archive: número del tablero
	Field    string // move: nombre o id del campo
	Option   string // move: nombre o id de la opción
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
	BoardID        *uuid.UUID
	Board          int
	BoardTitle     string
	FieldID        *uuid.UUID
	Field          string
	OptionID       *uuid.UUID
	Option         string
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

	boardVis string
	boardBy  *uuid.UUID
	limit    tokenLimit

	AddLabelID *uuid.UUID
	AddLabel   string

	Priority int // queue: -1, 0 o 1
}

// TokenLimited dice si la regla actúa con los límites del token con el que se creó o se encendió.
func (r Rule) TokenLimited() bool { return r.limit.Kind != "" }

// When dice cuándo actúa la regla.
func (r Rule) When() string {
	switch r.Trigger {
	case TriggerLabeled:
		if r.Label == "" {
			return "a un issue abierto le ponen una etiqueta que ya no existe"
		}
		return "a un issue abierto le ponen la etiqueta «" + r.Label + "»"
	case TriggerClosed:
		return "se cierra un issue"
	case TriggerOpened:
		return "se abre un issue"
	case TriggerFixed:
		return "entra un cambio que arregla un issue"
	}
	if r.Days == 1 {
		return "un issue abierto lleva 1 día sin actividad"
	}
	return fmt.Sprintf("un issue abierto lleva %d días sin actividad", r.Days)
}

// Then dice qué hace.
func (r Rule) Then() string {
	in, of := fmt.Sprintf("en el tablero #%d", r.Board), fmt.Sprintf("del tablero #%d", r.Board)
	if r.Board == 0 {
		in, of = "en un tablero que ya no existe", "de un tablero que ya no existe"
	}
	switch r.Action {
	case ActionAssign:
		if r.Assignee == "" {
			return "asignarlo a alguien que ya no existe"
		}
		return "asignarlo a " + r.Assignee
	case ActionMove:
		if r.Field == "" || r.Option == "" {
			return "ponerlo en una columna " + of
		}
		return "ponerlo en «" + r.Option + "» (" + r.Field + ") " + of
	case ActionArchive:
		return "archivarlo " + in
	case ActionLabel:
		if r.AddLabel == "" {
			return "ponerle una etiqueta que ya no existe"
		}
		return "ponerle la etiqueta «" + r.AddLabel + "»"
	case ActionQueue:
		return "ponerlo en la cola de agentes con prioridad " + issues.PriorityLabel(r.Priority)
	case ActionDue:
		if r.Days == 1 {
			return "ponerle fecha límite para el día siguiente, si no tiene"
		}
		return fmt.Sprintf("ponerle fecha límite a %d días, si no tiene", r.Days)
	case ActionUnassign:
		return "quitar a los agentes asignados"
	}
	return "avisar a sus asignados"
}

// Service gestiona las reglas y las aplica.
type Service struct {
	pool   *pgxpool.Pool
	q      store.Querier
	authz  *authz.Authorizer
	issues *issues.Service
	labels *labels.Service
	boards *boards.Service
	conv   *conv.Service
	reach  *community.Service // hasta dónde llega un agente (community.AgentReach)
	// Now es el reloj (para las pruebas); nil usa time.Now.
	Now func() time.Time
	// Catalog lee las plantillas de issue del proyecto; nil deja las de fábrica.
	Catalog func(ctx context.Context, p store.Project) (issues.Catalog, error)
}

// New crea el servicio.
func New(pool *pgxpool.Pool, q store.Querier, az *authz.Authorizer, iss *issues.Service, lab *labels.Service, bds *boards.Service, cv *conv.Service) *Service {
	return &Service{pool: pool, q: q, authz: az, issues: iss, labels: lab, boards: bds, conv: cv, reach: community.New(pool, q)}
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

const ruleSelect = `SELECT r.id, r.project_id, r.trigger, r.action, r.label_id, coalesce(l.name, ''), coalesce(r.stale_days, 0),
    r.assignee_user_id, coalesce(u.handle, r.assignee_agent), r.board_id, coalesce(b.number, 0), coalesce(b.title, ''),
    coalesce(b.visibility, ''), b.created_by, r.field_id, coalesce(f.name, ''), r.option_id, coalesce(o.name, ''),
    r.created_by, coalesce(c.handle, ''), r.created_at, r.enabled, r.disabled_reason, r.since, r.seen_until, r.throttled_at,
    r.token_kind, r.token_ref, r.token_perms, r.token_projects, r.token_orgs, r.add_label_id, coalesce(al.name, ''), r.queue_priority
FROM automation_rules r
LEFT JOIN labels al ON al.id = r.add_label_id
LEFT JOIN labels l ON l.id = r.label_id
LEFT JOIN users u ON u.id = r.assignee_user_id
LEFT JOIN boards b ON b.id = r.board_id
LEFT JOIN board_fields f ON f.id = r.field_id
LEFT JOIN board_options o ON o.id = r.option_id
LEFT JOIN users c ON c.id = r.created_by`

func scanRule(row pgx.Row) (Rule, error) {
	var r Rule
	err := row.Scan(&r.ID, &r.ProjectID, &r.Trigger, &r.Action, &r.LabelID, &r.Label, &r.Days,
		&r.AssigneeUserID, &r.Assignee, &r.BoardID, &r.Board, &r.BoardTitle,
		&r.boardVis, &r.boardBy, &r.FieldID, &r.Field, &r.OptionID, &r.Option,
		&r.CreatedBy, &r.Owner, &r.CreatedAt, &r.Enabled, &r.Reason, &r.Since, &r.SeenUntil, &r.ThrottledAt,
		&r.limit.Kind, &r.limit.Ref, &r.limit.Perms, &r.limit.Projects, &r.limit.Orgs, &r.AddLabelID, &r.AddLabel, &r.Priority)
	return r, err
}

func (s *Service) load(ctx context.Context, project, id uuid.UUID) (Rule, error) {
	r, err := scanRule(s.pool.QueryRow(ctx, ruleSelect+` WHERE r.project_id = $1 AND r.id = $2`, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// List devuelve las reglas del proyecto. De un tablero que actor no puede leer (boards.Access) no salen los nombres.
func (s *Service) List(ctx context.Context, actor authz.Actor, cp conv.Project) ([]Rule, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return nil, err
	}
	access := boards.Access{Authz: s.authz}
	rows, err := s.pool.Query(ctx, ruleSelect+` WHERE r.project_id = $1 ORDER BY r.created_at, r.id`, cp.ID)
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
		if r.BoardID != nil && !access.CanRead(ctx, actor, boards.Board{OrgID: cp.OrgID, Visibility: r.boardVis, CreatedBy: r.boardBy}) {
			out[i].BoardTitle, out[i].Field, out[i].Option = "", "", ""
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
	case ActionMove, ActionArchive:
		b, err := s.boards.Get(ctx, p.OrgID, in.Board)
		if errors.Is(err, boards.ErrNotFound) || err == nil && b.Closed() {
			return r, ErrBoard
		} else if err != nil {
			return r, err
		}
		id := b.ID
		r.BoardID, r.Board, r.BoardTitle = &id, b.Number, b.Title
		if in.Action == ActionArchive {
			break
		}
		fields, err := s.boards.Fields(ctx, b)
		if err != nil {
			return r, err
		}
		for _, f := range fields {
			if f.Kind != boards.KindSelect || f.ID.String() != in.Field && !strings.EqualFold(f.Name, in.Field) {
				continue
			}
			for _, o := range f.Options {
				if o.ID.String() == in.Option || strings.EqualFold(o.Name, in.Option) {
					fid, oid := f.ID, o.ID
					r.FieldID, r.Field, r.OptionID, r.Option = &fid, f.Name, &oid, o.Name
				}
			}
		}
		if r.OptionID == nil {
			return r, ErrColumn
		}
	}
	return r, nil
}

// pair dice si esa combinación de cuándo y qué hacer existe.
func pair(trigger, action string) bool {
	switch trigger {
	case TriggerLabeled, TriggerOpened, TriggerFixed:
		return action == ActionAssign || action == ActionMove || action == ActionLabel || action == ActionQueue && trigger == TriggerLabeled ||
			action == ActionDue && trigger != TriggerFixed
	case TriggerClosed:
		return action == ActionAssign || action == ActionMove || action == ActionLabel || action == ActionArchive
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
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM automation_rules WHERE project_id = $1`, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxRules {
			return ErrTooMany
		}
		return tx.QueryRow(ctx, `INSERT INTO automation_rules (project_id, trigger, action, label_id, stale_days, assignee_user_id,
    assignee_agent, board_id, field_id, option_id, created_by, since, seen_until, token_kind, token_ref, token_perms, token_projects, token_orgs, add_label_id, queue_priority)
VALUES ($1, $2, $3, $4, nullif($5::int, 0), $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
RETURNING id`, p.ID, r.Trigger, r.Action, r.LabelID, r.Days, r.AssigneeUserID, agent, r.BoardID, r.FieldID, r.OptionID,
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
	in := Input{Trigger: r.Trigger, Action: r.Action, Label: r.Label, Days: r.Days, Assignee: r.Assignee, Board: r.Board, AddLabel: r.AddLabel}
	if r.Action == ActionQueue {
		in.Priority = issues.PriorityLabel(r.Priority)
	}
	if r.FieldID != nil && r.OptionID != nil {
		in.Field, in.Option = r.FieldID.String(), r.OptionID.String()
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
