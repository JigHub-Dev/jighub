package issues

// El flujo de issues de un proyecto: cuánto se abre y cuánto se cierra, cuánto se tarda, quién cierra y qué lleva abierto
// demasiado. Es lo que mira quien dirige un enjambre para saber si la cola avanza o se acumula. Solo lee.

import (
	"context"
	"time"

	"jighub/internal/conv"
)

// FlowClosers es cuántos nombres de quien más cerró se dan.
const FlowClosers = 10

// Flow son las cifras del periodo que empieza en Since. Lo cerrado es lo que se cerró en él y sigue cerrado.
type Flow struct {
	Since      time.Time
	Opened     int64
	Resolved   int64
	NotPlanned int64
	Duplicate  int64
	ByChange   int64 // de los cerrados, los que cerró un cambio
	ByPeople   int64
	ByAgents   int64
	Reopened   int64 // veces que se reabrió algo en el periodo
	Unanswered int64 // abiertos en el periodo, aún abiertos y sin comentario de otro
	Open       FlowOpen
	Close      FlowTimes // de abierto a resuelto
	Response   FlowTimes // de abierto al primer comentario de otro, en lo abierto en el periodo
	Closers    []FlowCloser
	Weeks      []FlowWeek
}

// FlowOpen es lo que sigue abierto ahora, por antigüedad.
type FlowOpen struct{ Total, Unassigned, Under7, Under30, Under90, Over90 int64 }

// FlowTimes es una espera: de cuántos se sabe, mediana y percentil 90 en segundos (nil: ninguno).
type FlowTimes struct {
	Count       int64
	Median, P90 *float64
}

// FlowCloser es quien cerró.
type FlowCloser struct {
	Name     string
	Agent    bool
	Closed   int64
	Resolved int64
}

// FlowWeek es una semana (lunes, UTC).
type FlowWeek struct {
	Start  time.Time
	Opened int64
	Closed int64
}

// Flow calcula las cifras desde since. Quien llama comprueba que es del proyecto: da nombres de quien cerró.
func (s *Service) Flow(ctx context.Context, p conv.Project, since time.Time) (Flow, error) {
	out := Flow{Since: since, Closers: []FlowCloser{}, Weeks: []FlowWeek{}}
	now := s.Now()
	err := s.pool.QueryRow(ctx, `SELECT
    count(*) FILTER (WHERE created_at >= $2),
    count(*) FILTER (WHERE state = 'closed' AND closed_at >= $2 AND close_reason = 'resolved'),
    count(*) FILTER (WHERE state = 'closed' AND closed_at >= $2 AND close_reason = 'not_planned'),
    count(*) FILTER (WHERE state = 'closed' AND closed_at >= $2 AND close_reason = 'duplicate'),
    count(*) FILTER (WHERE state = 'closed' AND closed_at >= $2 AND closed_by_tx IS NOT NULL),
    count(*) FILTER (WHERE state = 'open'),
    count(*) FILTER (WHERE state = 'open' AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = issues.id)),
    count(*) FILTER (WHERE state = 'open' AND created_at > $3),
    count(*) FILTER (WHERE state = 'open' AND created_at <= $3 AND created_at > $4),
    count(*) FILTER (WHERE state = 'open' AND created_at <= $4 AND created_at > $5),
    count(*) FILTER (WHERE state = 'open' AND created_at <= $5),
    count(*) FILTER (WHERE state = 'closed' AND closed_at >= $2 AND close_reason = 'resolved' AND closed_at >= created_at),
    percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - created_at)::float8)
        FILTER (WHERE state = 'closed' AND closed_at >= $2 AND close_reason = 'resolved' AND closed_at >= created_at),
    percentile_cont(0.9) WITHIN GROUP (ORDER BY extract(epoch FROM closed_at - created_at)::float8)
        FILTER (WHERE state = 'closed' AND closed_at >= $2 AND close_reason = 'resolved' AND closed_at >= created_at)
FROM issues WHERE project_id = $1`, p.ID, since, now.AddDate(0, 0, -7), now.AddDate(0, 0, -30), now.AddDate(0, 0, -90)).Scan(
		&out.Opened, &out.Resolved, &out.NotPlanned, &out.Duplicate, &out.ByChange, &out.Open.Total, &out.Open.Unassigned,
		&out.Open.Under7, &out.Open.Under30, &out.Open.Under90, &out.Open.Over90, &out.Close.Count, &out.Close.Median, &out.Close.P90)
	if err != nil {
		return out, err
	}
	var openUnanswered int64
	err = s.pool.QueryRow(ctx, `SELECT count(r.at),
    count(*) FILTER (WHERE r.at IS NULL AND i.state = 'open'),
    percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM r.at - i.created_at)::float8),
    percentile_cont(0.9) WITHIN GROUP (ORDER BY extract(epoch FROM r.at - i.created_at)::float8)
FROM issues i LEFT JOIN LATERAL (
    SELECT min(c.created_at) AS at FROM conv_comments c
    WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = i.number::text AND c.role = 'comment'
      AND c.pending_by IS NULL AND c.author_kind <> 'system'
      AND (c.author_kind <> i.author_kind OR lower(c.author_name) <> lower(i.author_name))) r ON true
WHERE i.project_id = $1 AND i.created_at >= $2`, p.ID, since).Scan(
		&out.Response.Count, &openUnanswered, &out.Response.Median, &out.Response.P90)
	if err != nil {
		return out, err
	}
	out.Unanswered = openUnanswered
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM conv_events
WHERE project_id = $1 AND subject_kind = 'issue' AND kind = 'reopened' AND created_at >= $2`, p.ID, since).Scan(&out.Reopened); err != nil {
		return out, err
	}
	if err := s.flowClosers(ctx, p, &out); err != nil {
		return out, err
	}
	return out, s.flowWeeks(ctx, p, &out, now)
}

func (s *Service) flowClosers(ctx context.Context, p conv.Project, out *Flow) error {
	rows, err := s.pool.Query(ctx, `SELECT coalesce(e.actor_name, i.closed_by, ''), coalesce(e.actor_kind, ''),
    count(*), count(*) FILTER (WHERE i.close_reason = 'resolved')
FROM issues i LEFT JOIN LATERAL (
    SELECT actor_name, actor_kind FROM conv_events ev
    WHERE ev.project_id = i.project_id AND ev.subject_kind = 'issue' AND ev.subject_key = i.number::text AND ev.kind = 'closed'
    ORDER BY ev.id DESC LIMIT 1) e ON true
WHERE i.project_id = $1 AND i.state = 'closed' AND i.closed_at >= $2
GROUP BY 1, 2 ORDER BY 3 DESC, 1`, p.ID, out.Since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c FlowCloser
		var kind string
		if err := rows.Scan(&c.Name, &kind, &c.Closed, &c.Resolved); err != nil {
			return err
		}
		c.Agent = kind == "agent"
		switch kind {
		case "agent":
			out.ByAgents += c.Closed
		case "user":
			out.ByPeople += c.Closed
		}
		if len(out.Closers) < FlowClosers && c.Name != "" && kind != "system" {
			out.Closers = append(out.Closers, c)
		}
	}
	return rows.Err()
}

// flowWeeks da las semanas del periodo, también las que no tuvieron nada.
func (s *Service) flowWeeks(ctx context.Context, p conv.Project, out *Flow, now time.Time) error {
	rows, err := s.pool.Query(ctx, `SELECT w, sum(o)::bigint, sum(c)::bigint FROM (
    SELECT date_trunc('week', created_at AT TIME ZONE 'UTC') AS w, 1 AS o, 0 AS c FROM issues WHERE project_id = $1 AND created_at >= $2
    UNION ALL
    SELECT date_trunc('week', closed_at AT TIME ZONE 'UTC'), 0, 1 FROM issues WHERE project_id = $1 AND state = 'closed' AND closed_at >= $2
) x GROUP BY w`, p.ID, out.Since)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[string]FlowWeek{}
	for rows.Next() {
		var w FlowWeek
		if err := rows.Scan(&w.Start, &w.Opened, &w.Closed); err != nil {
			return err
		}
		seen[w.Start.Format(time.DateOnly)] = w
	}
	if err := rows.Err(); err != nil {
		return err
	}
	y, m, d := out.Since.UTC().Date()
	monday := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	monday = monday.AddDate(0, 0, -((int(monday.Weekday()) + 6) % 7))
	for ; !monday.After(now); monday = monday.AddDate(0, 0, 7) {
		w := seen[monday.Format(time.DateOnly)]
		w.Start = monday
		out.Weeks = append(out.Weeks, w)
	}
	return nil
}
