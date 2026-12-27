-- El parte del enjambre (internal/parte, docs/diseno/PARTE-DEL-ENJAMBRE.md): lo que pasó en un periodo. Quien llama ya
-- comprobó que quien lee es miembro de cada proyecto. Cada consulta lee como mucho un número fijo de filas.

-- name: ReportActivity :many
-- En cuáles de esos proyectos entró algo en el periodo, para preguntar a jig primero por ellos.
SELECT project_id, count(*)::int AS changes FROM trunk_index
WHERE project_id = ANY(sqlc.arg(projects)::uuid[]) AND landed_at >= sqlc.arg(since)::timestamptz AND landed_at <= sqlc.arg(until)::timestamptz
GROUP BY project_id;

-- name: ReportCounts :one
SELECT count(*) FILTER (WHERE kind = 'land')::int AS lands, count(*) FILTER (WHERE kind = 'revert')::int AS reverts
FROM trunk_index
WHERE project_id = sqlc.arg(project_id)::uuid AND landed_at >= sqlc.arg(since)::timestamptz AND landed_at <= sqlc.arg(until)::timestamptz;

-- name: ReportChanges :many
SELECT tx, agent, motive, landed_at FROM trunk_index
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'land'
  AND landed_at >= sqlc.arg(since)::timestamptz AND landed_at <= sqlc.arg(until)::timestamptz
ORDER BY landed_at DESC, tx DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportReverts :many
-- Cada reversión del periodo con el cambio que deshizo, sea de cuando sea. `why` es el motivo de la reversión.
SELECT r.tx, COALESCE(o.tx, 0)::bigint AS of_tx, COALESCE(o.agent, '')::text AS agent, COALESCE(o.motive, '')::text AS motive,
    r.motive AS why, r.landed_at
FROM trunk_index r
LEFT JOIN trunk_index o ON o.project_id = r.project_id AND o.tx = r.of_tx
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.kind = 'revert'
  AND r.landed_at >= sqlc.arg(since)::timestamptz AND r.landed_at <= sqlc.arg(until)::timestamptz
ORDER BY r.landed_at DESC, r.tx DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportExpiredQuestions :many
-- Las preguntas cuyo plazo venció en el periodo sin que nadie contestara; `corrected` si una persona la corrigió después.
SELECT id, agent, question, blocked, expires_at, fallback, (answer <> '')::boolean AS corrected FROM agent_questions
WHERE project_id = sqlc.arg(project_id)::uuid AND state IN ('expired', 'waiting')
  AND expires_at >= sqlc.arg(since)::timestamptz AND expires_at <= sqlc.arg(until)::timestamptz
ORDER BY expires_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportQueueDone :many
SELECT i.number, i.title, COALESCE(u.handle::text, '')::text AS agent, d.done_at
FROM issue_queue_done d
JOIN issues i ON i.id = d.issue_id AND i.project_id = d.project_id
LEFT JOIN users u ON u.id = d.holder_user
WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.done_at >= sqlc.arg(since)::timestamptz AND d.done_at <= sqlc.arg(until)::timestamptz
ORDER BY d.done_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportQueueAttempts :many
-- Lo que se intentó y no salió en el periodo: soltado, retirado, caducado o revertido.
SELECT i.number, i.title, a.agent, a.outcome, a.tried, a.why, a.ended_at
FROM issue_queue_attempts a
JOIN issues i ON i.id = a.issue_id AND i.project_id = a.project_id
WHERE a.project_id = sqlc.arg(project_id)::uuid AND a.ended_at >= sqlc.arg(since)::timestamptz AND a.ended_at <= sqlc.arg(until)::timestamptz
  AND (sqlc.arg(agent)::text = '' OR lower(a.agent) = lower(sqlc.arg(agent)::text))
ORDER BY a.ended_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportSpend :many
-- Los tokens que se enviaron o se corrigieron en el periodo, por quien los envió.
SELECT u.handle::text AS agent, sum(t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens)::bigint AS tokens
FROM agent_token_usage t JOIN users u ON u.id = t.account_id
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.updated_at >= sqlc.arg(since)::timestamptz AND t.updated_at <= sqlc.arg(until)::timestamptz
GROUP BY u.handle
ORDER BY sum(t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens) DESC, u.handle
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportSeen :one
SELECT report_seen FROM notification_prefs WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: ReportSeenSet :exec
-- Hasta dónde miró la persona el parte de un proyecto (scope es su id) o el de todos (scope vacío).
INSERT INTO notification_prefs (user_id, report_seen)
VALUES (sqlc.arg(user_id)::uuid, jsonb_build_object(sqlc.arg(scope)::text, sqlc.arg(mark)::text))
ON CONFLICT (user_id) DO UPDATE SET report_seen = notification_prefs.report_seen || EXCLUDED.report_seen, updated_at = now();

-- El informe de un agente. Quien llama ya decidió qué proyectos puede ver quien lee y en cuáles es miembro.

-- name: ReportAgentActivity :many
-- En qué proyectos dejó rastro: cambios que entraron o le revirtieron en el periodo, gasto, preguntas, cola y propuestas.
SELECT c.project_id::uuid AS project_id FROM trunk_index t JOIN change_authors c ON c.project_id = t.project_id AND c.tx = t.tx
WHERE c.author_id = sqlc.arg(agent)::uuid AND t.landed_at >= sqlc.arg(since)::timestamptz
UNION
SELECT r.project_id FROM trunk_index r JOIN change_authors c ON c.project_id = r.project_id AND c.tx = r.of_tx
WHERE r.kind = 'revert' AND r.landed_at >= sqlc.arg(since)::timestamptz AND c.author_id = sqlc.arg(agent)::uuid
UNION
SELECT u.project_id FROM agent_token_usage u WHERE u.account_id = sqlc.arg(agent)::uuid AND u.updated_at >= sqlc.arg(since)::timestamptz
UNION
SELECT a.project_id FROM agent_questions a WHERE a.asker = sqlc.arg(agent)::uuid AND (a.state = 'waiting' OR a.expires_at >= sqlc.arg(since)::timestamptz)
UNION
SELECT q.project_id FROM issue_queue q WHERE q.holder_user = sqlc.arg(agent)::uuid
UNION
SELECT d.project_id FROM issue_queue_done d WHERE d.holder_user = sqlc.arg(agent)::uuid AND d.done_at >= sqlc.arg(since)::timestamptz
UNION
SELECT p.project_id FROM proposals p WHERE p.author_id = sqlc.arg(agent)::uuid AND p.state = 'open'
UNION
-- Lo que sigue vivo a su nombre, sea de cuando sea: también lo que tomó con el token de quien responde por él.
SELECT h.project_id FROM issue_queue h JOIN users hu ON hu.id = sqlc.arg(agent)::uuid
WHERE lower(h.holder) = lower(hu.handle::text) AND h.holder_owner = COALESCE(hu.responsible_user_id, hu.responsible_org_id)
UNION
SELECT tr.project_id FROM task_runs tr WHERE tr.actor_id = sqlc.arg(agent)::uuid AND tr.state IN ('queued', 'running')
UNION
SELECT n.project_id FROM swarm_notes n WHERE n.author = sqlc.arg(agent)::uuid AND n.obsolete_at IS NULL AND (n.pinned OR n.expires_at > now())
UNION
SELECT pi.project_id FROM path_intents pi WHERE pi.user_id = sqlc.arg(agent)::uuid AND pi.expires_at > now()
UNION
SELECT tf.project_id FROM task_runs tf WHERE tf.created_at >= sqlc.arg(since)::timestamptz - interval '7 days'
  AND tf.actor_id = sqlc.arg(agent)::uuid AND tf.finished_at >= sqlc.arg(since)::timestamptz
UNION
SELECT dp.project_id FROM deployments dp WHERE dp.requested_by_id = sqlc.arg(agent)::uuid AND dp.created_at >= sqlc.arg(since)::timestamptz;

-- name: ReportAgentChanges :many
SELECT t.tx, t.motive, t.landed_at FROM trunk_index t
JOIN change_authors c ON c.project_id = t.project_id AND c.tx = t.tx
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.kind = 'land' AND c.author_id = sqlc.arg(agent)::uuid
  AND t.landed_at >= sqlc.arg(since)::timestamptz AND t.landed_at <= sqlc.arg(until)::timestamptz
ORDER BY t.landed_at DESC, t.tx DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentCount :one
SELECT count(*)::int FROM trunk_index t
JOIN change_authors c ON c.project_id = t.project_id AND c.tx = t.tx
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.kind = 'land' AND c.author_id = sqlc.arg(agent)::uuid
  AND t.landed_at >= sqlc.arg(since)::timestamptz AND t.landed_at <= sqlc.arg(until)::timestamptz;

-- name: ReportAgentReverts :many
-- Lo suyo que se deshizo en el periodo, haya entrado cuando haya entrado.
SELECT r.tx, o.tx AS of_tx, o.motive, r.motive AS why, r.landed_at
FROM trunk_index r
JOIN trunk_index o ON o.project_id = r.project_id AND o.tx = r.of_tx
JOIN change_authors c ON c.project_id = o.project_id AND c.tx = o.tx
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.kind = 'revert' AND c.author_id = sqlc.arg(agent)::uuid
  AND r.landed_at >= sqlc.arg(since)::timestamptz AND r.landed_at <= sqlc.arg(until)::timestamptz
ORDER BY r.landed_at DESC, r.tx DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentHolding :many
-- Lo de su cuenta y lo que tomó con su nombre usando el token de quien responde por él.
SELECT i.number, i.title, q.taken_at, q.expires_at
FROM issue_queue q JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
JOIN users a ON a.id = sqlc.arg(agent)::uuid
WHERE q.project_id = sqlc.arg(project_id)::uuid AND i.state = 'open'
  AND (q.holder_user = a.id OR (lower(q.holder) = lower(a.handle::text) AND q.holder_owner = COALESCE(a.responsible_user_id, a.responsible_org_id)))
ORDER BY q.expires_at, i.number
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentDone :many
SELECT i.number, i.title, d.done_at
FROM issue_queue_done d JOIN issues i ON i.id = d.issue_id AND i.project_id = d.project_id
WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.holder_user = sqlc.arg(agent)::uuid
  AND d.done_at >= sqlc.arg(since)::timestamptz AND d.done_at <= sqlc.arg(until)::timestamptz
ORDER BY d.done_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentQuestions :many
-- Las que siguen esperando respuesta y las que vencieron en el periodo.
SELECT id, question, blocked, state, expires_at, fallback, (answer <> '')::boolean AS corrected FROM agent_questions
WHERE project_id = sqlc.arg(project_id)::uuid AND asker = sqlc.arg(agent)::uuid
  AND (state = 'waiting' OR (state = 'expired' AND expires_at >= sqlc.arg(since)::timestamptz AND expires_at <= sqlc.arg(until)::timestamptz))
ORDER BY expires_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentProposals :many
SELECT number, title, created_at FROM proposals
WHERE project_id = sqlc.arg(project_id)::uuid AND author_id = sqlc.arg(agent)::uuid AND state = 'open'
ORDER BY number DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentIntents :many
-- Sus avisos de intención vivos: los de su cuenta y los que puso con su nombre quien responde por él.
SELECT x.user_id, x.agent, x.path, x.note, x.expires_at
FROM path_intents x JOIN users a ON a.id = sqlc.arg(agent)::uuid
WHERE x.project_id = sqlc.arg(project_id)::uuid AND x.expires_at > now()
  AND (x.user_id = a.id OR (split_part(lower(x.agent), '/', 1) = lower(a.handle::text) AND x.user_id = a.responsible_user_id))
ORDER BY x.created_at, x.path
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportAgentTokens :one
SELECT COALESCE(sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0)::bigint
FROM agent_token_usage
WHERE project_id = sqlc.arg(project_id)::uuid AND account_id = sqlc.arg(agent)::uuid
  AND updated_at >= sqlc.arg(since)::timestamptz AND updated_at <= sqlc.arg(until)::timestamptz;

-- name: ReportVerify :one
-- Las corridas del verificador que empezaron en el periodo (run_ms son milisegundos Unix).
SELECT count(*)::int AS runs, count(*) FILTER (WHERE NOT ok)::int AS red, COALESCE(sum(duration_ms), 0)::bigint AS duration_ms
FROM verify_runs
WHERE project_id = sqlc.arg(project_id)::uuid AND run_ms >= sqlc.arg(since_ms)::bigint AND run_ms <= sqlc.arg(until_ms)::bigint;

-- name: ReportTaskRuns :one
-- Las tareas que llegaron a correr y terminaron en el periodo; sin agent, las de todos.
SELECT count(*)::int AS runs, count(*) FILTER (WHERE state IN ('failed', 'lost'))::int AS failed,
    COALESCE(sum(duration_ms), 0)::bigint AS duration_ms
FROM task_runs
WHERE project_id = sqlc.arg(project_id)::uuid AND created_at >= sqlc.arg(since)::timestamptz - interval '7 days'
  AND started_at IS NOT NULL AND finished_at >= sqlc.arg(since)::timestamptz AND finished_at <= sqlc.arg(until)::timestamptz
  AND (sqlc.narg(agent)::uuid IS NULL OR actor_id = sqlc.narg(agent)::uuid);

-- name: ReportDeployments :many
-- Los despliegues pedidos o terminados en el periodo; sin agent, los de todos.
SELECT d.id, e.name AS environment, d.tx, d.state, d.rollback, d.requested_by, d.decided_by, d.created_at, d.finished_at
FROM deployments d JOIN environments e ON e.id = d.environment_id AND e.project_id = d.project_id
WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.created_at <= sqlc.arg(until)::timestamptz
  AND (d.created_at >= sqlc.arg(since)::timestamptz OR d.finished_at >= sqlc.arg(since)::timestamptz)
  AND (sqlc.narg(agent)::uuid IS NULL OR d.requested_by_id = sqlc.narg(agent)::uuid)
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ReportWrongProjects :many
-- Cuáles de estos proyectos tienen en el periodo algo que leer: reversiones, intentos de la cola sin salir o despliegues. Con
-- las mismas condiciones que ReportReverts, ReportQueueAttempts y ReportDeployments, para no preguntar proyecto por proyecto
-- por lo que casi nunca hay.
SELECT p.id::uuid AS project_id,
    EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = p.id AND r.kind = 'revert'
        AND r.landed_at >= sqlc.arg(since)::timestamptz AND r.landed_at <= sqlc.arg(until)::timestamptz)::boolean AS reverted,
    EXISTS (SELECT 1 FROM issue_queue_attempts a WHERE a.project_id = p.id
        AND a.ended_at >= sqlc.arg(since)::timestamptz AND a.ended_at <= sqlc.arg(until)::timestamptz)::boolean AS failed,
    EXISTS (SELECT 1 FROM deployments d WHERE d.project_id = p.id AND d.created_at <= sqlc.arg(until)::timestamptz
        AND (d.created_at >= sqlc.arg(since)::timestamptz OR d.finished_at >= sqlc.arg(since)::timestamptz))::boolean AS deployed
FROM unnest(sqlc.arg(project_ids)::uuid[]) AS p (id);
