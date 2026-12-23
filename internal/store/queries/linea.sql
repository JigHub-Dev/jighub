-- La línea de tiempo del informe de un agente (internal/parte/linea.go). Solo lee lo que ya se guarda. Quién ve cada fila lo
-- decide quien llama.

-- name: TimelineEvents :many
-- Lo que se anotó de la cola, los frenos y los atascos: lo que nombra a ese agente (su cuenta o un nombre «agente/subagente»)
-- y, de las paradas y reanudaciones, lo que no nombra a ninguno (vale para todo el proyecto).
SELECT e.kind, e.data, e.created_at FROM events e
WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.kind = ANY(sqlc.arg(kinds)::text[])
  AND e.created_at >= sqlc.arg(since)::timestamptz AND e.created_at <= sqlc.arg(until)::timestamptz
  AND (e.data->>'agent_id' = (sqlc.arg(agent)::uuid)::text
    OR lower(split_part(COALESCE(e.data->>'agent', ''), '/', 1)) = lower(sqlc.arg(handle)::text)
    OR (e.data->>'actor_id' = (sqlc.arg(agent)::uuid)::text AND e.kind IN ('queue.taken', 'queue.released', 'queue.relayed', 'agent.stuck'))
    OR (e.kind IN ('agent.stopped', 'agent.resumed') AND NOT jsonb_exists(e.data, 'agent') AND NOT jsonb_exists(e.data, 'agent_id')))
ORDER BY e.created_at DESC, e.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineAgentAudit :many
-- Cuándo lo pararon, lo pusieron en pausa o lo reanudaron, de lo que quede en la auditoría.
SELECT a.at, a.action, COALESCE(a.detail->>'motivo', '')::text AS reason FROM audit_events a
WHERE a.resource_kind = 'agent' AND a.resource_id = sqlc.arg(handle)::text AND a.action = ANY(sqlc.arg(actions)::text[]) AND a.result = 'ok'
  AND a.at >= sqlc.arg(since)::timestamptz AND a.at <= sqlc.arg(until)::timestamptz
ORDER BY a.at DESC, a.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineFreezeBlocked :many
-- Las veces que una congelación le frenó una entrada.
SELECT a.at FROM audit_events a
WHERE a.actor_id = sqlc.arg(agent)::uuid AND a.action = sqlc.arg(action)::text AND a.resource_id = sqlc.arg(project)::text
  AND a.at >= sqlc.arg(since)::timestamptz AND a.at <= sqlc.arg(until)::timestamptz
ORDER BY a.at DESC, a.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineFreezes :many
-- Las ventanas de congelación que rigieron en algún momento del periodo. Una quitada acaba cuando se quitó.
SELECT w.trunk::text AS trunk, w.reason::text AS reason, w.starts_at, LEAST(w.ends_at, COALESCE(w.cancelled_at, w.ends_at))::timestamptz AS stops_at
FROM freeze_windows w
WHERE w.project_id = sqlc.arg(project_id)::uuid AND w.starts_at <= sqlc.arg(until)::timestamptz
  AND LEAST(w.ends_at, COALESCE(w.cancelled_at, w.ends_at)) > sqlc.arg(since)::timestamptz
  AND (w.cancelled_at IS NULL OR w.cancelled_at > w.starts_at)
ORDER BY w.starts_at, w.id
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineQuestions :many
-- Sus preguntas hechas en el periodo o que seguían abiertas al empezar.
SELECT q.question, q.blocked, q.state, q.created_at, q.closed_at, q.expires_at FROM agent_questions q
JOIN users a ON a.id = sqlc.arg(agent)::uuid
WHERE q.project_id = sqlc.arg(project_id)::uuid
  AND (q.asker = a.id OR (lower(split_part(q.agent, '/', 1)) = lower(a.handle::text) AND q.owner = COALESCE(a.responsible_user_id, a.responsible_org_id)))
  AND q.created_at <= sqlc.arg(until)::timestamptz
  AND (q.created_at >= sqlc.arg(since)::timestamptz OR COALESCE(q.closed_at, q.expires_at) >= sqlc.arg(since)::timestamptz)
ORDER BY q.created_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineErrands :many
-- Los recados que le mandaron: a su cuenta, o a su nombre usando el token de quien responde por él.
SELECT e.body, e.author, e.author_name, e.created_at, e.delivered_at, e.read_at FROM agent_errands e
JOIN users a ON a.id = sqlc.arg(agent)::uuid
WHERE e.project_id = sqlc.arg(project_id)::uuid
  AND (e.account = a.id OR (lower(split_part(e.agent, '/', 1)) = lower(a.handle::text) AND e.account = a.responsible_user_id))
  AND e.created_at <= sqlc.arg(until)::timestamptz
  AND (e.created_at >= sqlc.arg(since)::timestamptz OR e.delivered_at >= sqlc.arg(since)::timestamptz OR e.read_at >= sqlc.arg(since)::timestamptz)
ORDER BY e.created_at DESC, e.id
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineQueueRows :many
-- Las tomas de la cola que dejaron fila: la terminada, el intento que no salió y la que sigue tomada (how vacío).
SELECT i.number, i.title, x.taken_at::timestamptz AS taken_at, x.ended_at::timestamptz AS ended_at, x.how::text AS how, x.why::text AS why
FROM (
    SELECT d.issue_id, d.taken_at, d.done_at AS ended_at, 'terminada'::text AS how, ''::text AS why
    FROM issue_queue_done d
    WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.holder_user = sqlc.arg(agent)::uuid
    UNION ALL
    SELECT t.issue_id, t.taken_at, t.ended_at, t.outcome AS how, t.why
    FROM issue_queue_attempts t JOIN users ta ON ta.id = sqlc.arg(agent)::uuid
    WHERE t.project_id = sqlc.arg(project_id)::uuid AND lower(split_part(t.agent, '/', 1)) = lower(ta.handle::text)
    UNION ALL
    SELECT q.issue_id, q.taken_at, NULL::timestamptz AS ended_at, ''::text AS how, ''::text AS why
    FROM issue_queue q JOIN users qa ON qa.id = sqlc.arg(agent)::uuid
    WHERE q.project_id = sqlc.arg(project_id)::uuid AND q.holder <> ''
      AND (q.holder_user = qa.id OR (lower(q.holder) = lower(qa.handle::text) AND q.holder_owner = COALESCE(qa.responsible_user_id, qa.responsible_org_id)))
) x
JOIN issues i ON i.id = x.issue_id AND i.project_id = sqlc.arg(project_id)::uuid
WHERE (x.ended_at IS NULL OR x.ended_at >= sqlc.arg(since)::timestamptz)
  AND (x.taken_at IS NULL OR x.taken_at <= sqlc.arg(until)::timestamptz)
ORDER BY COALESCE(x.ended_at, x.taken_at) DESC, i.number
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineStuckNow :many
-- Lo que dice ahora quien sigue diciendo que está atascado.
SELECT p.line, p.stuck_since FROM agent_progress p
WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.account = sqlc.arg(agent)::uuid AND p.stuck AND p.expires_at > sqlc.arg(now)::timestamptz
ORDER BY p.said_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineSignals :many
-- Solo horas: otras cosas suyas que no tienen línea propia pero dicen que estaba ahí.
SELECT x.at::timestamptz AS at FROM (
    SELECT p.created_at AS at FROM proposals p WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.author_id = sqlc.arg(agent)::uuid
    UNION ALL
    SELECT i.created_at AS at FROM issues i WHERE i.project_id = sqlc.arg(project_id)::uuid AND i.author_id = sqlc.arg(agent)::uuid
    UNION ALL
    SELECT c.created_at AS at FROM conv_comments c
    WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.author_id = sqlc.arg(agent)::uuid AND c.pending_by IS NULL
    UNION ALL
    SELECT r.created_at AS at FROM task_runs r WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.actor_id = sqlc.arg(agent)::uuid
    UNION ALL
    SELECT d.created_at AS at FROM deployments d WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.requested_by_id = sqlc.arg(agent)::uuid
    UNION ALL
    SELECT u.updated_at AS at FROM agent_token_usage u WHERE u.project_id = sqlc.arg(project_id)::uuid AND u.account_id = sqlc.arg(agent)::uuid
    UNION ALL
    SELECT g.said_at AS at FROM agent_progress g WHERE g.project_id = sqlc.arg(project_id)::uuid AND g.account = sqlc.arg(agent)::uuid
) x
WHERE x.at >= sqlc.arg(since)::timestamptz AND x.at <= sqlc.arg(until)::timestamptz
ORDER BY x.at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TimelineHours :one
SELECT timezone, days, from_min, to_min, updated_at FROM agent_hours WHERE agent_id = sqlc.arg(agent_id);
