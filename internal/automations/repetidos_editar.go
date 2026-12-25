package automations

// Cambiar una repetición sin borrarla (docs/diseno/issues-repetidos.md). Pide lo que pediría crearla como queda, además de
// poder tocar la que hay, y la deja a nombre de quien la cambia: lo que se abra lo ha escrito esa persona.

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

// inputOf es lo que habría que pedir para crear r tal como está.
func inputOf(r Recurring) RecurringInput {
	skip := r.SkipIfOpen
	in := RecurringInput{Title: r.Title, Body: r.Body, Template: r.Template, Labels: r.Labels, Assignees: r.Assignees, Type: r.Type,
		Every: r.Every, Hour: r.Hour, SkipIfOpen: &skip, Queue: r.Queue, Needs: r.Needs, Folders: r.Folders, Plan: r.Plan}
	switch r.Every {
	case EveryWeek:
		in.Weekdays, in.EveryWeeks = r.Weekdays, r.EveryWeeks
	case EveryMonth:
		in.Day = r.Day
	}
	if !skip {
		in.MaxOpen = r.MaxOpen
	}
	if r.Queue {
		in.Priority, in.Size, in.Level = issues.PriorityLabel(r.Priority), issues.SizeLabel(r.Size), issues.LevelLabel(r.Level)
	}
	return in
}

// EditRecurring cambia una repetición: change recibe lo que tiene hoy y toca lo que quiera. Sigue encendida o apagada como
// estaba, salvo que enabled diga otra cosa: entra en la misma escritura. La próxima fecha solo se recalcula si cambia el
// horario o si se enciende.
func (s *Service) EditRecurring(ctx context.Context, actor authz.Actor, cp conv.Project, id uuid.UUID, change func(*RecurringInput), enabled ...bool) (Recurring, error) {
	p, old, err := s.own(ctx, actor, cp, id)
	if err != nil {
		return Recurring{}, err
	}
	one := []Recurring{old}
	if err := s.planLabelNames(ctx, cp, one); err != nil {
		return Recurring{}, err
	}
	old = one[0]
	in := inputOf(old)
	change(&in)
	// Lo que solo vale en la cola o con el tope abierto se va con ello: quien lo quita no tiene que vaciar lo demás.
	if old.Queue && !in.Queue {
		in.Priority, in.Needs, in.Folders, in.Size, in.Level = "", nil, nil, "", ""
	}
	if !old.SkipIfOpen && in.SkipIfOpen != nil && *in.SkipIfOpen && in.MaxOpen == old.MaxOpen {
		in.MaxOpen = 0
	}
	if err := s.authorize(ctx, actor, p, cp, in.Queue || len(in.Plan) > 0); err != nil {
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
	same := r.Every == old.Every && r.EveryWeeks == old.EveryWeeks && slices.Equal(r.Weekdays, old.Weekdays) && r.Day == old.Day && r.Hour == old.Hour
	next := NextDate(r.Every, r.Weekdays, r.EveryWeeks, r.Day, r.Hour, time.Time{}, s.now())
	skip := in.SkipIfOpen == nil || *in.SkipIfOpen
	var on *bool // nil: se queda como está
	if len(enabled) > 0 && enabled[0] != old.Enabled {
		on = &enabled[0]
	}
	if on != nil && *on { // como SetRecurringEnabled: desde ahora, sin recuperar las saltadas
		if err := s.mayOpen(ctx, actor, p, r.picked()); err != nil {
			return r, err
		}
		var prev time.Time // cada dos semanas sigue en las mismas semanas que antes de la pausa
		if same {
			prev = old.NextAt
		}
		next, same = NextDate(r.Every, r.Weekdays, r.EveryWeeks, r.Day, r.Hour, prev, s.now()), false
	}
	var plan any // NULL sin plan
	if len(r.stored) > 0 {
		plan = r.stored
	}
	tag, err := s.pool.Exec(ctx, `UPDATE recurring_issues SET title = $3, body = $4, template = $5, label_ids = $6, assignees = $7,
    type_id = $8, every = $9, weekdays = $10, every_weeks = $11, month_day = $12, hour = $13, created_by = $14,
    next_at = CASE WHEN $15::boolean THEN next_at ELSE $16::timestamptz END, token_kind = $17, token_ref = $18, token_perms = $19,
    token_projects = $20, token_orgs = $21, skip_if_open = $22, max_open = $23, queue = $24, priority = $25, needs = $26,
    plan = $27, folders = $28, size = $29, level = $30, disabled_reason = '', checked_at = NULL, skipped_at = NULL,
    skipped_number = NULL, enabled = COALESCE($31::boolean, enabled)
WHERE project_id = $1 AND id = $2`,
		p.ID, id, r.Title, r.Body, r.Template, r.LabelIDs, r.Assignees, r.TypeID, r.Every, r.Weekdays, r.EveryWeeks, r.Day, r.Hour,
		actor.ID, same, next, limit.Kind, limit.Ref, limit.Perms, limit.Projects, limit.Orgs, skip, r.MaxOpen, r.Queue, r.Priority,
		r.Needs, plan, r.Folders, r.Size, r.Level, on)
	if err != nil {
		return r, err
	}
	if tag.RowsAffected() == 0 {
		return r, ErrRecurringNotFound
	}
	s.recordRecurring(ctx, actor, cp, audit.AutomationUpdated, id, map[string]any{"editada": true, "cada": r.Every,
		"con_token": limit.Kind != "", "en_cola": r.queued(), "tareas": len(r.stored)})
	if on != nil && *on {
		s.recordRecurring(ctx, actor, cp, audit.AutomationEnabled, id, map[string]any{"con_token": limit.Kind != ""})
	} else if on != nil {
		s.recordRecurring(ctx, actor, cp, audit.AutomationPaused, id, nil)
	}
	out, err := s.loadRecurring(ctx, p.ID, id)
	if err != nil {
		return out, err
	}
	one = []Recurring{out}
	err = s.planLabelNames(ctx, cp, one)
	return one[0], err
}
