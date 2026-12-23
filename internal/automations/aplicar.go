package automations

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type candidate struct {
	number int
	title  string
	at     time.Time // cuándo pasó lo que la dispara
	key    string    // qué vez fue: una regla actúa una sola vez por cada una
}

// candidates son los issues a los que la regla tiene algo que hacer: lo que la dispara pasó en (from, until], la acción no
// está ya hecha y no consta en el registro. La usan la vista previa y la ejecución.
func (s *Service) candidates(ctx context.Context, r Rule, from, until time.Time, limit int) ([]candidate, error) {
	args := []any{r.ProjectID, from, until}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	var at, prefix, sql string
	switch r.Trigger {
	case TriggerLabeled:
		at, prefix = "la.applied_at", "l"
		// Lo que puso una regla no cuenta: así una regla no dispara otra.
		sql = ` FROM label_applications la
JOIN issues i ON i.project_id = la.project_id AND i.number = CASE WHEN la.subject_kind = 'issue' THEN la.subject_key::int END
WHERE la.project_id = $1 AND la.subject_kind = 'issue' AND la.label_id = ` + arg(r.LabelID) + ` AND la.applied_by <> ` + arg(bot.Name) + ` AND i.state = 'open'`
	case TriggerOpened:
		at, prefix = "i.created_at", "o"
		sql = ` FROM issues i WHERE i.project_id = $1 AND i.state = 'open'`
	case TriggerFixed:
		// Solo los `fixes` que valieron (sin permiso, sin cuenta o de git quedan como `refs`) y no se revirtieron. El issue
		// puede haberse cerrado ya con ese mismo cambio.
		at, prefix = "fl.created_at", "f"
		sql = ` FROM issue_land_links fl JOIN issues i ON i.project_id = fl.issue_project_id AND i.number = fl.issue_number
WHERE fl.issue_project_id = $1 AND fl.rel = 'fixes' AND fl.state NOT IN ('reverted', 'skipped')`
	case TriggerClosed:
		at, prefix = "i.closed_at", "c"
		sql = ` FROM issues i WHERE i.project_id = $1 AND i.state = 'closed' AND i.updated_at > $2`
	default:
		at, prefix = "i.updated_at", "s"
		sql = ` FROM issues i WHERE i.project_id = $1 AND i.state = 'open'`
	}
	key := "'" + prefix + "' || (extract(epoch FROM " + at + ") * 1000000)::bigint::text"
	sql += " AND " + at + " > $2 AND " + at + " <= $3"
	switch r.Action {
	case ActionLabel:
		sql += ` AND NOT EXISTS (SELECT 1 FROM label_applications ya WHERE ya.project_id = i.project_id AND ya.subject_kind = 'issue'
    AND ya.subject_key = i.number::text AND ya.label_id = ` + arg(r.AddLabelID) + `)`
		// Al abrirse, la regla pone un valor por omisión: no pisa el de su grupo exclusivo que ya trajera el issue.
		if g := labels.Group(r.AddLabel); g != "" && r.Trigger == TriggerOpened {
			sql += ` AND NOT EXISTS (SELECT 1 FROM label_applications og JOIN labels ol ON ol.id = og.label_id WHERE og.project_id = i.project_id
    AND og.subject_kind = 'issue' AND og.subject_key = i.number::text AND starts_with(lower(ol.name), lower(` + arg(g+"::") + `::text)))`
		}
	case ActionAssign:
		sql += ` AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) = lower(` + arg(r.Assignee) + `::text))`
	case ActionMove:
		sql += ` AND NOT EXISTS (SELECT 1 FROM board_items bi JOIN board_values v ON v.item_id = bi.id AND v.field_id = ` + arg(r.FieldID) + `
    WHERE bi.board_id = ` + arg(r.BoardID) + ` AND bi.project_id = i.project_id AND bi.issue_number = i.number AND bi.archived_at IS NULL
      AND v.option_id = ` + arg(r.OptionID) + `)`
	case ActionUnassign: // lo que alguien tiene tomado de la cola lo vigila su plazo, no esta regla
		sql += ` AND EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.kind = 'agent')
    AND NOT EXISTS (SELECT 1 FROM issue_queue iq WHERE iq.issue_id = i.id AND iq.holder <> '')`
	case ActionDue: // una fecha que alguien puso manda
		sql += ` AND i.due_on IS NULL`
	case ActionQueue: // lo que ya está en la cola no se toca: volver a ponerlo borraría sus intentos
		sql += ` AND NOT EXISTS (SELECT 1 FROM issue_queue iq WHERE iq.issue_id = i.id)`
	case ActionArchive:
		sql += ` AND EXISTS (SELECT 1 FROM board_items bi WHERE bi.board_id = ` + arg(r.BoardID) + ` AND bi.project_id = i.project_id
    AND bi.issue_number = i.number AND bi.archived_at IS NULL)`
	}
	sql += ` AND NOT EXISTS (SELECT 1 FROM automation_runs x WHERE x.rule_id = ` + arg(r.ID) + ` AND x.issue_number = i.number AND x.event_key = ` + key + `)`
	sql = "SELECT i.number, i.title, " + at + ", " + key + sql + " ORDER BY " + at + ", i.number LIMIT " + arg(limit)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.number, &c.title, &c.at, &c.key); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// RunDue hace una pasada: las reglas que toca mirar (como mucho rulesPerPass), cada una con el contexto de su organización.
// Devuelve cuántas acciones hizo, contando los issues que se repiten. El fallo de una regla se anota y no para las demás.
func (s *Service) RunDue(ctx context.Context) (int, error) {
	all := rls.Maintenance(ctx, "automatizaciones: qué reglas toca mirar y qué registro vence")
	now := s.now()
	if _, err := s.pool.Exec(all, `DELETE FROM automation_runs WHERE id IN (SELECT id FROM automation_runs WHERE at < $1 LIMIT 1000)`,
		now.Add(-runsKept)); err != nil {
		return 0, err
	}
	rows, err := s.pool.Query(all, `SELECT r.id, p.org_id FROM automation_rules r JOIN projects p ON p.id = r.project_id
WHERE r.enabled AND NOT p.issues_off AND p.archived_at IS NULL AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL
  AND (r.checked_at IS NULL OR r.checked_at < $1)
ORDER BY r.checked_at NULLS FIRST LIMIT $2`, now.Add(-eventEvery), rulesPerPass)
	if err != nil {
		return 0, err
	}
	type due struct{ Rule, Org uuid.UUID }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return 0, err
	}
	total := 0
	for _, d := range list {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := s.runRule(rls.WithOrg(ctx, d.Org), d.Rule)
		total += n
		if err != nil {
			slog.Warn("automatizaciones: la regla no se pudo aplicar; se reintenta", "regla", d.Rule, "error", err)
		}
	}
	n, err := s.runRecurringDue(ctx, all)
	return total + n, err
}

func (s *Service) runRule(ctx context.Context, id uuid.UUID) (int, error) {
	now := s.now()
	tag, err := s.pool.Exec(ctx, `UPDATE automation_rules SET checked_at = $2 WHERE id = $1 AND enabled`, id, now)
	if err != nil || tag.RowsAffected() == 0 {
		return 0, err
	}
	r, err := scanRule(s.pool.QueryRow(ctx, ruleSelect+` WHERE r.id = $1`, id))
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
	board, reason, err := s.check(ctx, r, p)
	if err != nil {
		return 0, err
	}
	if reason != "" {
		return 0, s.disable(ctx, r, p, cp, reason)
	}
	// Permisos y token se miran en cada pasada, para que una regla que ya no vale no se vea encendida; los issues de «sin
	// actividad», solo cada hora.
	tag, err = s.pool.Exec(ctx, `UPDATE automation_rules SET scanned_at = $2
WHERE id = $1 AND (trigger <> 'stale' OR scanned_at IS NULL OR scanned_at < $3)`, r.ID, now, now.Add(-staleEvery))
	if err != nil || tag.RowsAffected() == 0 {
		return 0, err
	}

	var ofRule, ofProject int
	// Lo que hicieron reglas ya borradas de la misma clase cuenta como de esta: borrar y volver a crear no reinicia el tope.
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE rule_id = $1 OR rule_id IS NULL AND action = $4), count(*)
FROM automation_runs WHERE project_id = $2 AND at > $3`, r.ID, p.ID, now.Add(-time.Hour), r.Action).Scan(&ofRule, &ofProject); err != nil {
		return 0, err
	}
	budget := min(batchSize, RuleHourly-ofRule, ProjectHourly-ofProject)
	if budget <= 0 {
		_, err := s.pool.Exec(ctx, `UPDATE automation_rules SET throttled_at = $2 WHERE id = $1`, r.ID, now)
		return 0, err
	}

	from, until := r.SeenUntil.Add(-overlap), now
	if r.Trigger == TriggerStale {
		until = now.AddDate(0, 0, -r.Days)
	} else if from.Before(r.Since) {
		from = r.Since
	}
	found, err := s.candidates(ctx, r, from, until, budget+1)
	if err != nil {
		return 0, err
	}
	more := len(found) > budget
	if more {
		found = found[:budget]
	}
	done := 0
	for _, c := range found {
		var run int64
		err := s.pool.QueryRow(ctx, `INSERT INTO automation_runs (rule_id, project_id, issue_number, event_key, result, at, action)
VALUES ($1, $2, $3, $4, 'pending', $5, $6) ON CONFLICT ON CONSTRAINT automation_runs_once DO NOTHING RETURNING id`,
			r.ID, p.ID, c.number, c.key, now, r.Action).Scan(&run)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return done, err
		}
		// Lo que hace una regla no dispara las reglas del tablero.
		acted := s.act(boards.WithoutRules(ctx), r, board, cp, c.number)
		// Lo que pasó con lo reclamado se anota aunque la pasada se esté cortando: si no, quedaría «sin terminar» para siempre.
		keep, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		var stop bool
		switch {
		case acted == nil:
			_, err = s.pool.Exec(keep, `UPDATE automation_runs SET result = 'done' WHERE id = $1`, run)
			done++
		case errors.Is(acted, issues.ErrNotFound) || errors.Is(acted, issues.ErrState) || errors.Is(acted, boards.ErrIssue):
			err = s.failRun(keep, run, "issue")
		case errors.Is(acted, errLabeler):
			err = s.failRun(keep, run, ReasonLabeler)
		case permanent(acted) != "":
			stop = true
			err = errors.Join(s.failRun(keep, run, permanent(acted)), s.disable(keep, r, p, cp, permanent(acted)))
		default: // pasajero: se suelta para la próxima pasada, sin mover la marca
			stop = true
			_, err = s.pool.Exec(keep, `DELETE FROM automation_runs WHERE id = $1`, run)
			err = errors.Join(acted, err)
		}
		cancel()
		if stop || err != nil {
			return done, err
		}
	}
	// La marca avanza solo por lo que ya se miró: lo que quedó fuera por un tope espera, no se pierde.
	seen := until
	var throttled *time.Time
	if more {
		seen = found[len(found)-1].at
		if budget < batchSize {
			throttled = &now
		}
	}
	_, err = s.pool.Exec(ctx, `UPDATE automation_rules SET seen_until = $2, throttled_at = $3 WHERE id = $1`, r.ID, seen, throttled)
	return done, err
}

// check vuelve a comprobar los permisos y lo que la regla señala. Devuelve el tablero si la acción lo usa, y el código por
// el que hay que apagarla si ya no puede actuar. Un fallo de la base no la apaga.
func (s *Service) check(ctx context.Context, r Rule, p store.Project) (boards.Board, string, error) {
	var b boards.Board
	if r.CreatedBy == nil {
		return b, ReasonOwner, nil
	}
	u, err := s.q.GetUser(ctx, *r.CreatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ReasonOwner, nil
	} else if err != nil {
		return b, "", err
	}
	// Tres comprobaciones y tienen que valer todas: la cuenta hoy, el token como se guardó y el token como está hoy.
	owner := authz.ActorOf(u)
	if ok, err := s.reaches(ctx, u, p.OrgID); err != nil {
		return b, "", err
	} else if !ok {
		return b, ReasonOwner, nil
	}
	withToken, alive, err := s.limited(ctx, owner, r.limit)
	if err != nil {
		return b, "", err
	}
	if !alive {
		return b, ReasonToken, nil
	}
	for i, actor := range append([]authz.Actor{owner}, withToken...) {
		err := s.may(ctx, actor, p)
		if err == nil {
			err = s.canDo(ctx, actor, p, r.Action)
		}
		if errors.Is(err, ErrForbidden) {
			if i == 0 {
				return b, ReasonOwner, nil
			}
			return b, ReasonToken, nil
		} else if err != nil {
			return b, "", err
		}
	}
	if r.Trigger == TriggerLabeled && r.LabelID == nil {
		return b, ReasonLabel, nil
	}
	switch r.Action {
	case ActionLabel:
		if r.AddLabelID == nil {
			return b, ReasonLabel, nil
		}
	case ActionAssign:
		if r.Assignee == "" {
			return b, ReasonAssignee, nil
		}
	case ActionMove, ActionArchive:
		if r.BoardID == nil || r.Action == ActionMove && (r.FieldID == nil || r.OptionID == nil) {
			return b, ReasonBoard, nil
		}
		// Se busca en la organización del proyecto: un tablero de otra no sale.
		b, err = s.boards.Get(ctx, p.OrgID, r.Board)
		if errors.Is(err, boards.ErrNotFound) || err == nil && (b.ID != *r.BoardID || b.Closed()) {
			return b, ReasonBoard, nil
		} else if err != nil {
			return b, "", err
		}
	}
	return b, "", nil
}

// permanent es el código de apagado de un fallo que no se arregla reintentando.
func permanent(err error) string {
	switch {
	case errors.Is(err, issues.ErrAssignee):
		return ReasonAssignee
	case errors.Is(err, labels.ErrNotFound): // una heredada que el proyecto tapó con otra suya
		return ReasonLabel
	case errors.Is(err, boards.ErrClosed), errors.Is(err, boards.ErrNotFound), errors.Is(err, boards.ErrField), errors.Is(err, boards.ErrOption):
		return ReasonBoard
	}
	return ""
}

func (s *Service) act(ctx context.Context, r Rule, b boards.Board, cp conv.Project, number int) error {
	switch r.Action {
	case ActionQueue:
		return s.enqueue(ctx, r, cp, number)
	case ActionUnassign:
		return s.release(ctx, cp, number)
	case ActionDue:
		return s.issues.SetDue(ctx, cp, number, bot, s.now().UTC().AddDate(0, 0, r.Days).Format(time.DateOnly))
	case ActionLabel:
		_, err := s.labels.ApplyMissing(ctx, issues.Subject(cp, number), *r.AddLabelID, bot)
		return err
	case ActionAssign:
		return s.issues.Assign(ctx, cp, number, bot, r.Assignee)
	case ActionMove:
		return s.boards.PutInColumn(ctx, b, cp.ID, number, *r.FieldID, *r.OptionID, bot)
	case ActionArchive:
		return s.boards.Archive(ctx, b, cp.ID, number)
	}
	return s.notify(ctx, r, cp, number)
}

// release quita a los agentes asignados; las personas se quedan.
func (s *Service) release(ctx context.Context, cp conv.Project, number int) error {
	i, err := s.issues.Load(ctx, cp, number)
	if err != nil {
		return err
	}
	for _, a := range i.Assignees {
		if a.Kind != "agent" {
			continue
		}
		if err := s.issues.Unassign(ctx, cp, number, bot, a.Name); err != nil {
			return err
		}
	}
	return nil
}

// notify avisa a los asignados; si el issue no tiene, a quien responde por la regla. Notify no avisa a quien ya no lo lee.
func (s *Service) notify(ctx context.Context, r Rule, cp conv.Project, number int) error {
	i, err := s.issues.Load(ctx, cp, number)
	if err != nil {
		return err
	}
	sub := issues.Subject(cp, number)
	if len(i.Assignees) == 0 {
		return s.conv.Notify(ctx, sub, r.CreatedBy, "", "stale", bot, i.Title)
	}
	for _, a := range i.Assignees {
		agent := ""
		if a.UserID == nil {
			if a.Kind != "agent" {
				continue
			}
			agent = a.Name
		}
		if err := s.conv.Notify(ctx, sub, a.UserID, agent, "stale", bot, i.Title); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) failRun(ctx context.Context, run int64, code string) error {
	_, err := s.pool.Exec(ctx, `UPDATE automation_runs SET result = 'failed', code = $2 WHERE id = $1`, run, code)
	return err
}

// disable apaga una regla que ya no puede actuar, avisa a quien mantiene el proyecto y lo audita. El aviso dice cuándo actuaba,
// no de quién era ni por qué se apagó (eso está en los ajustes).
func (s *Service) disable(ctx context.Context, r Rule, p store.Project, cp conv.Project, code string) error {
	full := cp.OrgSlug + "/" + cp.Slug
	off, err := s.turnOff(ctx, p, offNotice{
		kind: notify.KindRuleOff, subject: "regla " + r.ID.String(), href: "/" + full + "/ajustes/automatizaciones",
		title: "Se apagó una automatización en " + full + ": la de cuando " + r.When() + ".",
	}, `UPDATE automation_rules SET enabled = false, disabled_reason = $2 WHERE id = $1 AND enabled`, r.ID, code)
	if err != nil || !off {
		return err
	}
	slog.Info("automatizaciones: regla apagada", "regla", r.ID, "motivo", code)
	org := cp.OrgID
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.AutomationDisabled, ResourceKind: "automation",
		ResourceID: r.ID.String(), Detail: map[string]any{"proyecto": cp.Slug, "motivo": code}})
	return nil
}

// offNotice es el aviso de algo que se apagó solo.
type offNotice struct {
	kind                 notify.Kind
	subject, title, href string
}

// turnOff corre el UPDATE que apaga y, si encontró algo encendido, avisa a quien mantiene el proyecto y puede verlo. Todo en una
// transacción: se avisa una vez.
func (s *Service) turnOff(ctx context.Context, p store.Project, n offNotice, update string, args ...any) (bool, error) {
	kind := string(n.kind)
	people, err := notify.AuthzDirectory{Q: s.q, A: s.authz}.Approvers(ctx, p)
	if err != nil {
		return false, err
	}
	var tell []uuid.UUID
	readers := notify.NewReader(s.q)
	for _, user := range people {
		sees, err := readers.UserSees(ctx, user, kind, p.ID)
		if err != nil {
			return false, err
		}
		if sees {
			tell = append(tell, user)
		}
	}
	off := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, update, args...)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		off = true
		q := store.New(tx)
		for _, user := range tell {
			_, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
				UserID: user, ProjectID: &p.ID, Kind: kind, Subject: n.subject, Title: n.title, Href: n.href, Detail: []byte("{}"),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				_, err = q.InsertNotification(ctx, store.InsertNotificationParams{
					UserID: user, ProjectID: &p.ID, Kind: kind, Urgency: string(notify.Immediate), Subject: n.subject, Title: n.title, Href: n.href, Detail: []byte("{}"),
				})
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return off && err == nil, err
}
