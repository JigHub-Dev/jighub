package automations

// Issues que se repiten (docs/diseno/issues-repetidos.md): una automatización cuyo disparo es el reloj. Comparte con las reglas
// quién manda (manage), el límite del token (limitOf, limited) y la pasada (RunDue).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const (
	EveryWeek  = "week"
	EveryMonth = "month"

	MaxRecurring    = 20 // por proyecto
	maxRecurAssign  = 10
	maxRecurLabels  = 20
	maxTitleRunes   = 200
	ReasonTemplate  = "plantilla"
	ReasonContent   = "contenido"
	recurringSchema = "jighub:repetidos:"
)

var (
	ErrRecurringNotFound = errors.New("no existe esa repetición")
	ErrSchedule          = errors.New("la frecuencia es cada semana (un día) o cada mes (del 1 al 31), a una hora de 0 a 23 UTC")
	ErrTemplate          = errors.New("el proyecto no tiene esa plantilla de issue")
	ErrTemplateRequired  = errors.New("este proyecto exige una plantilla para abrir issues: elige una")
	ErrTemplateBody      = errors.New("con una plantilla, el texto sale de ella: deja la descripción vacía")
	ErrTooManyRecurring  = fmt.Errorf("este proyecto ya tiene %d issues que se repiten: borra alguno antes", MaxRecurring)
	ErrTooManyPicked     = fmt.Errorf("como mucho %d etiquetas y %d responsables", maxRecurLabels, maxRecurAssign)

	// errTaken: otra pasada ya creó el issue de esta fecha, o se pausó mientras tanto.
	errTaken = errors.New("esa fecha ya está atendida")
)

// Weekdays son los nombres de los días, con el índice de time.Weekday.
var Weekdays = []string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"}

// NextDate es la primera fecha del calendario estrictamente posterior a after, en UTC. Un día del mes que el mes no tiene
// cae en su último día.
func NextDate(every string, weekday, monthDay, hour int, after time.Time) time.Time {
	after = after.UTC()
	y, m, d := after.Date()
	if every == EveryWeek {
		t := time.Date(y, m, d, hour, 0, 0, 0, time.UTC).AddDate(0, 0, (weekday-int(after.Weekday())+7)%7)
		if !t.After(after) {
			t = t.AddDate(0, 0, 7)
		}
		return t
	}
	for i := 0; ; i++ {
		first := time.Date(y, m+time.Month(i), 1, hour, 0, 0, 0, time.UTC)
		last := first.AddDate(0, 1, -1).Day()
		if t := first.AddDate(0, 0, min(monthDay, last)-1); t.After(after) {
			return t
		}
	}
}

// RecurringInput es lo que pide quien crea una repetición, por nombre.
type RecurringInput struct {
	Title     string
	Body      string
	Template  string // nombre de archivo de la plantilla, sin extensión
	Labels    []string
	Assignees []string
	Type      string
	Every     string // week | month
	Weekday   int    // con week: 0 domingo … 6 sábado
	Day       int    // con month: 1 a 31
	Hour      int    // UTC
}

// Recurring es una repetición guardada, con los nombres de lo que señala.
type Recurring struct {
	ID         uuid.UUID
	ProjectID  uuid.UUID
	Title      string
	Body       string
	Template   string
	LabelIDs   []uuid.UUID
	Labels     []string
	Assignees  []string
	TypeID     *uuid.UUID
	Type       string
	Every      string
	Weekday    int
	Day        int
	Hour       int
	CreatedBy  *uuid.UUID
	Owner      string
	CreatedAt  time.Time
	Enabled    bool
	Reason     string
	NextAt     time.Time
	LastAt     *time.Time
	LastNumber int

	limit tokenLimit
}

// TokenLimited dice si actúa con los límites del token con el que se creó o se encendió.
func (r Recurring) TokenLimited() bool { return r.limit.Kind != "" }

// Schedule dice cuándo se crea, en llano y con la zona horaria.
func (r Recurring) Schedule() string {
	at := fmt.Sprintf("a las %02d:00 UTC", r.Hour)
	if r.Every == EveryWeek {
		day := Weekdays[((r.Weekday%7)+7)%7]
		return "cada " + day + " " + at
	}
	s := fmt.Sprintf("el día %d de cada mes %s", r.Day, at)
	if r.Day > 28 {
		s += " (en los meses más cortos, el último día)"
	}
	return s
}

const recurringSelect = `SELECT r.id, r.project_id, r.title, r.body, r.template, r.label_ids,
    array(SELECT l.name FROM labels l WHERE l.id = ANY(r.label_ids) ORDER BY lower(l.name)), r.assignees, r.type_id,
    coalesce(t.name, ''), r.every, r.weekday, r.month_day, r.hour, r.created_by, coalesce(c.handle, ''), r.created_at, r.enabled,
    r.disabled_reason, r.next_at, r.last_at, coalesce(r.last_number, 0),
    r.token_kind, r.token_ref, r.token_perms, r.token_projects, r.token_orgs
FROM recurring_issues r
LEFT JOIN issue_types t ON t.id = r.type_id
LEFT JOIN users c ON c.id = r.created_by`

func scanRecurring(row pgx.Row) (Recurring, error) {
	var r Recurring
	err := row.Scan(&r.ID, &r.ProjectID, &r.Title, &r.Body, &r.Template, &r.LabelIDs, &r.Labels, &r.Assignees, &r.TypeID,
		&r.Type, &r.Every, &r.Weekday, &r.Day, &r.Hour, &r.CreatedBy, &r.Owner, &r.CreatedAt, &r.Enabled,
		&r.Reason, &r.NextAt, &r.LastAt, &r.LastNumber,
		&r.limit.Kind, &r.limit.Ref, &r.limit.Perms, &r.limit.Projects, &r.limit.Orgs)
	return r, err
}

func (s *Service) loadRecurring(ctx context.Context, project, id uuid.UUID) (Recurring, error) {
	r, err := scanRecurring(s.pool.QueryRow(ctx, recurringSelect+` WHERE r.project_id = $1 AND r.id = $2`, project, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrRecurringNotFound
	}
	return r, err
}

// ListRecurring devuelve las repeticiones del proyecto, de la más vieja a la más nueva.
func (s *Service) ListRecurring(ctx context.Context, actor authz.Actor, cp conv.Project) ([]Recurring, error) {
	if _, err := s.manage(ctx, actor, cp); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, recurringSelect+` WHERE r.project_id = $1 ORDER BY r.created_at, r.id`, cp.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recurring
	for rows.Next() {
		r, err := scanRecurring(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Templates son las plantillas de issue del proyecto en la punta del tronco.
func (s *Service) Templates(ctx context.Context, p store.Project) (issues.Catalog, error) {
	if s.Catalog == nil {
		return issues.DefaultCatalog(), nil
	}
	return s.Catalog(ctx, p)
}

// mayOpen pide lo que haría falta para abrir ese issue a mano, además de project.settings (may): comentar, y ordenar el
// trabajo si se le ponen etiquetas, responsables o tipo.
func (s *Service) mayOpen(ctx context.Context, actor authz.Actor, p store.Project, picked bool) error {
	acts := []authz.Action{authz.ProjectRead, authz.ProjectComment}
	if picked {
		acts = append(acts, authz.ProjectLand)
	}
	for _, act := range acts {
		d, err := s.authz.Decide(ctx, actor, act, authz.ProjectRes(p))
		if err != nil {
			return err
		}
		if !d.Allowed {
			return ErrForbidden
		}
	}
	return nil
}

func (r Recurring) picked() bool {
	return len(r.LabelIDs) > 0 || len(r.Assignees) > 0 || r.TypeID != nil
}

func clean(list []string, trim string) []string {
	out := []string{}
	for _, v := range list {
		v = strings.TrimPrefix(strings.TrimSpace(v), trim)
		if v != "" && !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, v) }) {
			out = append(out, v)
		}
	}
	return out
}

func validSchedule(in RecurringInput) bool {
	if in.Hour < 0 || in.Hour > 23 {
		return false
	}
	switch in.Every {
	case EveryWeek:
		return in.Weekday >= 0 && in.Weekday <= 6
	case EveryMonth:
		return in.Day >= 1 && in.Day <= 31
	}
	return false
}

// resolveRecurring convierte lo pedido en una repetición, comprobando que existe lo que señala y que actor puede pedirlo.
func (s *Service) resolveRecurring(ctx context.Context, actor authz.Actor, p store.Project, cp conv.Project, in RecurringInput) (Recurring, error) {
	r := Recurring{ProjectID: p.ID, Title: strings.Join(strings.Fields(in.Title), " "), Body: strings.TrimSpace(in.Body),
		Template: strings.TrimSpace(in.Template), Every: in.Every, Hour: in.Hour, Day: 1, LabelIDs: []uuid.UUID{}}
	if p.IssuesOff {
		return r, issues.ErrSectionOff
	}
	if n := utf8.RuneCountInString(r.Title); n < 1 || n > maxTitleRunes {
		return r, issues.ErrTitle
	}
	if !validSchedule(in) {
		return r, ErrSchedule
	}
	if r.Every == EveryWeek {
		r.Weekday = in.Weekday
	} else {
		r.Day = in.Day
	}
	cat, err := s.Templates(ctx, p)
	if err != nil {
		return r, err
	}
	if r.Template == "" {
		if !cat.BlankEnabled {
			return r, ErrTemplateRequired
		}
		if len(r.Body) > conv.MaxBody {
			return r, conv.ErrTooLong
		}
		if _, err := conv.ReadOpening(ctx, r.Body); err != nil {
			return r, err
		}
	} else {
		if r.Body != "" {
			return r, ErrTemplateBody
		}
		if _, found := issues.FindTemplate(cat.Templates, r.Template); !found {
			return r, ErrTemplate
		}
	}
	labelNames := clean(in.Labels, "")
	r.Assignees = clean(in.Assignees, "@")
	if len(labelNames) > maxRecurLabels || len(r.Assignees) > maxRecurAssign {
		return r, ErrTooManyPicked
	}
	if len(labelNames) > 0 {
		all, err := s.labels.Effective(ctx, cp)
		if err != nil {
			return r, err
		}
		for _, name := range labelNames {
			found := false
			for _, l := range all {
				if strings.EqualFold(l.Name, name) {
					r.LabelIDs, found = append(r.LabelIDs, l.ID), true
					break
				}
			}
			if !found {
				return r, ErrLabel
			}
		}
	}
	if len(r.Assignees) > 0 {
		if err := s.issues.CheckAssignees(ctx, cp, r.Assignees); err != nil {
			return r, err
		}
	}
	if name := strings.TrimSpace(in.Type); name != "" {
		t, err := s.issues.TypeByName(ctx, p.OrgID, name)
		if err != nil {
			return r, err
		}
		r.TypeID, r.Type = &t.ID, t.Name
	}
	return r, s.mayOpen(ctx, actor, p, r.picked())
}

// CreateRecurring guarda una repetición a nombre de actor. El primer issue se crea en la próxima fecha.
func (s *Service) CreateRecurring(ctx context.Context, actor authz.Actor, cp conv.Project, in RecurringInput) (Recurring, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return Recurring{}, err
	}
	r, err := s.resolveRecurring(ctx, actor, p, cp, in)
	if err != nil {
		return r, err
	}
	limit, err := s.limitOf(ctx, actor)
	if err != nil {
		return r, err
	}
	next := NextDate(r.Every, r.Weekday, r.Day, r.Hour, s.now())
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($2::text || current_schema() || ':' || $1::uuid::text, 0))`, p.ID, recurringSchema); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM recurring_issues WHERE project_id = $1`, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxRecurring {
			return ErrTooManyRecurring
		}
		return tx.QueryRow(ctx, `INSERT INTO recurring_issues (project_id, title, body, template, label_ids, assignees, type_id, every,
    weekday, month_day, hour, created_by, next_at, token_kind, token_ref, token_perms, token_projects, token_orgs)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18) RETURNING id`,
			p.ID, r.Title, r.Body, r.Template, r.LabelIDs, r.Assignees, r.TypeID, r.Every, r.Weekday, r.Day, r.Hour,
			actor.ID, next, limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs).Scan(&r.ID)
	})
	if err != nil {
		return r, err
	}
	s.recordRecurring(ctx, actor, cp, audit.AutomationCreated, r.ID, map[string]any{"cada": r.Every, "con_token": limit.Kind != ""})
	return s.loadRecurring(ctx, p.ID, r.ID)
}

// SetRecurringEnabled pausa o enciende. Encenderla la deja a nombre de actor (con los límites de su token, si es un token) y
// la próxima fecha es la siguiente desde ahora: no recupera las saltadas. Dice false si ya estaba así.
func (s *Service) SetRecurringEnabled(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID, on bool) (bool, error) {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return false, err
	}
	r, err := s.loadRecurring(ctx, p.ID, id)
	if err != nil {
		return false, err
	}
	if r.Enabled == on {
		return false, nil
	}
	if !on {
		tag, err := s.pool.Exec(ctx, `UPDATE recurring_issues SET enabled = false, disabled_reason = '' WHERE project_id = $1 AND id = $2 AND enabled`, p.ID, id)
		if err != nil || tag.RowsAffected() == 0 {
			return false, err
		}
		s.recordRecurring(ctx, actor, cp, audit.AutomationPaused, id, nil)
		return true, nil
	}
	if err := s.mayOpen(ctx, actor, p, r.picked()); err != nil {
		return false, err
	}
	if r.Template != "" {
		cat, err := s.Templates(ctx, p)
		if err != nil {
			return false, err
		}
		if _, found := issues.FindTemplate(cat.Templates, r.Template); !found {
			return false, ErrTemplate
		}
	}
	limit, err := s.limitOf(ctx, actor)
	if err != nil {
		return false, err
	}
	next := NextDate(r.Every, r.Weekday, r.Day, r.Hour, s.now())
	tag, err := s.pool.Exec(ctx, `UPDATE recurring_issues SET enabled = true, disabled_reason = '', created_by = $3, next_at = $4,
    checked_at = NULL, token_kind = $5, token_ref = $6, token_perms = $7, token_projects = $8, token_orgs = $9
WHERE project_id = $1 AND id = $2 AND NOT enabled`, p.ID, id, actor.ID, next, limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	s.recordRecurring(ctx, actor, cp, audit.AutomationEnabled, id, map[string]any{"con_token": limit.Kind != ""})
	return true, nil
}

// DeleteRecurring borra una repetición. Los issues que creó se quedan.
func (s *Service) DeleteRecurring(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID) error {
	p, err := s.manage(ctx, actor, cp)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM recurring_issues WHERE project_id = $1 AND id = $2`, p.ID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrRecurringNotFound
	}
	s.recordRecurring(ctx, actor, cp, audit.AutomationDeleted, id, nil)
	return nil
}

func (s *Service) recordRecurring(ctx context.Context, actor authz.Actor, cp conv.Project, action string, id uuid.UUID, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["proyecto"] = cp.Slug
	ip, _ := ctx.Value(ipKey{}).(string)
	org := cp.OrgID
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &org, Action: action, ResourceKind: "recurring_issue", ResourceID: id.String(), IP: ip,
		Detail: detail}.By(actor))
}

// runRecurringDue mira las repeticiones encendidas (permisos y token en cada pasada) y crea el issue de las que les toca.
// all es el contexto de mantenimiento con el que se buscan.
func (s *Service) runRecurringDue(ctx, all context.Context) (int, error) {
	rows, err := s.pool.Query(all, `SELECT r.id, p.org_id FROM recurring_issues r JOIN projects p ON p.id = r.project_id
WHERE r.enabled AND NOT p.issues_off AND p.archived_at IS NULL AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
  AND (r.checked_at IS NULL OR r.checked_at < $1)
ORDER BY r.checked_at NULLS FIRST LIMIT $2`, s.now().Add(-eventEvery), rulesPerPass)
	if err != nil {
		return 0, err
	}
	type due struct{ ID, Org uuid.UUID }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return 0, err
	}
	total := 0
	for _, d := range list {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := s.runRecurring(rls.WithOrg(ctx, d.Org), d.ID)
		total += n
		if err != nil {
			slog.Warn("issues repetidos: no se pudo crear; se reintenta", "repeticion", d.ID, "error", err)
		}
	}
	return total, nil
}

func (s *Service) runRecurring(ctx context.Context, id uuid.UUID) (int, error) {
	now := s.now()
	tag, err := s.pool.Exec(ctx, `UPDATE recurring_issues SET checked_at = $2 WHERE id = $1 AND enabled`, id, now)
	if err != nil || tag.RowsAffected() == 0 {
		return 0, err
	}
	r, err := scanRecurring(s.pool.QueryRow(ctx, recurringSelect+` WHERE r.id = $1`, id))
	if err != nil {
		return 0, err
	}
	p, err := s.q.GetProjectByID(ctx, r.ProjectID)
	if err != nil {
		return 0, err
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return 0, err
	}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
	owner, reason, err := s.checkRecurring(ctx, r, p)
	if err != nil {
		return 0, err
	}
	if reason != "" {
		return 0, s.disableRecurring(ctx, r, p, cp, reason)
	}
	if r.NextAt.After(now) {
		return 0, nil
	}
	in, reason, err := s.compose(ctx, r, p, cp)
	if err != nil {
		return 0, err
	}
	if reason != "" {
		return 0, s.disableRecurring(ctx, r, p, cp, reason)
	}
	// La fecha siguiente es la primera futura: si se saltaron varias, se crea un solo issue. Avanzarla es lo primero de la
	// transacción que lo crea: otra pasada espera en la fila, ya no la encuentra igual y no crea nada.
	next := NextDate(r.Every, r.Weekday, r.Day, r.Hour, now)
	in.Lock = func(ctx context.Context, _ store.Querier) error {
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return errors.New("issues repetidos: sin transacción")
		}
		tag, err := tx.Exec(ctx, `UPDATE recurring_issues SET next_at = $3, last_at = $4 WHERE id = $1 AND enabled AND next_at = $2`,
			r.ID, r.NextAt, next, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errTaken
		}
		return nil
	}
	in.InTx = func(ctx context.Context, _ store.Querier, number int) error {
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return errors.New("issues repetidos: sin transacción")
		}
		_, err := tx.Exec(ctx, `UPDATE recurring_issues SET last_number = $2 WHERE id = $1`, r.ID, number)
		return err
	}
	author := conv.User(owner.ID, owner.Handle)
	if owner.Kind == "agent" {
		author.Kind = "agent"
	}
	_, err = s.issues.Create(ctx, cp, author, in)
	switch {
	case err == nil:
		return 1, nil
	case errors.Is(err, errTaken), errors.Is(err, issues.ErrSectionOff):
		return 0, nil
	case errors.Is(err, issues.ErrTitle), errors.Is(err, conv.ErrTooLong):
		return 0, s.disableRecurring(ctx, r, p, cp, ReasonContent)
	}
	// Pasajero (cupo de escritura, una importación en marcha, la base): la fecha no avanzó y se reintenta.
	return 0, err
}

// checkRecurring vuelve a comprobar quién responde por ella. Devuelve su cuenta, o el código por el que hay que apagarla. Un
// fallo de la base no la apaga.
func (s *Service) checkRecurring(ctx context.Context, r Recurring, p store.Project) (store.User, string, error) {
	var u store.User
	if r.CreatedBy == nil {
		return u, ReasonOwner, nil
	}
	u, err := s.q.GetUser(ctx, *r.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ReasonOwner, nil
	} else if err != nil {
		return u, "", err
	}
	owner := authz.ActorOf(u)
	if ok, err := s.reaches(ctx, u, p.OrgID); err != nil {
		return u, "", err
	} else if !ok {
		return u, ReasonOwner, nil
	}
	if blocked, err := s.reach.BlockedInProject(ctx, p.ID, u); err != nil {
		return u, "", err
	} else if blocked {
		return u, ReasonOwner, nil
	}
	allowed := func(actor authz.Actor) error {
		if err := s.may(ctx, actor, p); err != nil {
			return err
		}
		return s.mayOpen(ctx, actor, p, r.picked())
	}
	// La cuenta antes que el token: suspenderla revoca también sus tokens, y lo que pasó es que la cuenta ya no puede.
	if err := allowed(owner); errors.Is(err, ErrForbidden) {
		return u, ReasonOwner, nil
	} else if err != nil {
		return u, "", err
	}
	withToken, alive, err := s.limited(ctx, owner, r.limit)
	if err != nil {
		return u, "", err
	}
	if !alive {
		return u, ReasonToken, nil
	}
	for _, actor := range withToken {
		if err := allowed(actor); errors.Is(err, ErrForbidden) {
			return u, ReasonToken, nil
		} else if err != nil {
			return u, "", err
		}
	}
	return u, "", nil
}

// compose arma el issue con lo que hay hoy: la plantilla del tronco, las etiquetas que existen y los responsables que aún
// pueden serlo.
func (s *Service) compose(ctx context.Context, r Recurring, p store.Project, cp conv.Project) (issues.CreateInput, string, error) {
	in := issues.CreateInput{Title: r.Title, Body: r.Body, TypeID: r.TypeID}
	var tpl issues.Template
	if r.Template != "" {
		cat, err := s.Templates(ctx, p)
		if err != nil {
			return in, "", err
		}
		t, found := issues.FindTemplate(cat.Templates, r.Template)
		if !found {
			return in, ReasonTemplate, nil
		}
		tpl, in.Kind, in.Body = t, t.Kind, templateBody(t)
		if len(in.Body) > conv.MaxBody {
			return in, ReasonContent, nil
		}
	}
	if len(r.LabelIDs) > 0 || len(tpl.Labels) > 0 {
		all, err := s.labels.Effective(ctx, cp)
		if err != nil {
			return in, "", err
		}
		in.LabelIDs = tpl.LabelIDs(all)
		for _, l := range all {
			if slices.Contains(r.LabelIDs, l.ID) && !slices.Contains(in.LabelIDs, l.ID) {
				in.LabelIDs = append(in.LabelIDs, l.ID)
			}
		}
	}
	names := s.issues.CurrentAssignees(ctx, issues.Template{Assignees: r.Assignees}).Assignees // quien cambió de nombre sigue asignado
	if len(tpl.Assignees) > 0 {
		people, err := s.issues.Candidates(ctx, cp)
		if err != nil {
			return in, "", err
		}
		names = clean(append(names, s.issues.CurrentAssignees(ctx, tpl).AssigneesAmong(people)...), "@")
	}
	for _, name := range names {
		err := s.issues.CheckAssignees(ctx, cp, []string{name})
		if err == nil {
			in.Assignees = append(in.Assignees, name)
		} else if !errors.Is(err, issues.ErrAssignee) && !errors.Is(err, issues.ErrAgentName) {
			return in, "", err
		}
	}
	if in.TypeID == nil && tpl.Type != "" { // uno que la organización no tiene se deja fuera, como al abrir a mano
		t, err := s.issues.TypeByName(ctx, cp.OrgID, tpl.Type)
		if err == nil {
			in.TypeID = &t.ID
		} else if !errors.Is(err, issues.ErrType) {
			return in, "", err
		}
	}
	return in, "", nil
}

// templateBody es el texto de un issue salido de una plantilla sin que nadie conteste: el de una de markdown, o los apartados
// de un formulario con su valor inicial o vacíos, y sus casillas sin marcar.
func templateBody(t issues.Template) string {
	if !t.Form {
		return t.Body
	}
	var sections []string
	for _, f := range t.Fields {
		if !f.Answerable() {
			continue
		}
		sections = append(sections, "### "+f.Label+"\n\n"+f.Untouched())
	}
	if len(sections) == 0 {
		return ""
	}
	return strings.Join(sections, "\n\n") + "\n"
}

// disableRecurring apaga una repetición y lo audita. Si es porque quien la puso ya no puede (sin acceso, cuenta suspendida o
// desactivada), avisa además en la bandeja a quien mantiene el proyecto, sin decir de la cuenta ni del motivo. El apagado y los
// avisos van en la misma transacción y solo los hace quien la encuentra encendida: se avisa una vez.
func (s *Service) disableRecurring(ctx context.Context, r Recurring, p store.Project, cp conv.Project, code string) error {
	var tell []uuid.UUID
	kind := string(notify.KindRecurringOff)
	if code == ReasonOwner {
		people, err := notify.AuthzDirectory{Q: s.q, A: s.authz}.Approvers(ctx, p)
		if err != nil {
			return err
		}
		readers := notify.NewReader(s.q)
		for _, user := range people {
			sees, err := readers.UserSees(ctx, user, kind, p.ID)
			if err != nil {
				return err
			}
			if sees {
				tell = append(tell, user)
			}
		}
	}
	full := cp.OrgSlug + "/" + cp.Slug
	title := "Se apagó un issue que se repite en " + full + ": «" + r.Title + "». Quien lo puso ya no puede abrirlo."
	href, subject := "/"+full+"/ajustes/issues-repetidos", "repeticion "+r.ID.String()
	off := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE recurring_issues SET enabled = false, disabled_reason = $2 WHERE id = $1 AND enabled`, r.ID, code)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		off = true
		q := store.New(tx)
		for _, user := range tell {
			_, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
				UserID: user, ProjectID: &p.ID, Kind: kind, Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				_, err = q.InsertNotification(ctx, store.InsertNotificationParams{
					UserID: user, ProjectID: &p.ID, Kind: kind, Urgency: string(notify.Immediate), Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
				})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || !off {
		return err
	}
	slog.Info("issues repetidos: apagado solo", "repeticion", r.ID, "motivo", code)
	org := cp.OrgID
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.AutomationDisabled, ResourceKind: "recurring_issue",
		ResourceID: r.ID.String(), Detail: map[string]any{"proyecto": cp.Slug, "motivo": code}})
	return nil
}
