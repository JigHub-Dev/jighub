-- Preguntas de los agentes (migración 20261231620200_preguntas_de_agentes.sql, internal/issues/preguntas.go).

-- name: QuestionCounts :one
SELECT
    count(*) FILTER (WHERE state = 'waiting' AND owner = sqlc.arg(owner)::uuid AND lower(agent) = lower(sqlc.arg(agent)::text)) AS by_agent,
    count(*) FILTER (WHERE state = 'waiting' AND owner = sqlc.arg(owner)::uuid) AS by_owner,
    count(*) FILTER (WHERE state = 'waiting') AS total,
    count(*) FILTER (WHERE owner = sqlc.arg(owner)::uuid AND created_at > sqlc.arg(since)::timestamptz) AS recent
FROM agent_questions
WHERE project_id = sqlc.arg(project_id) AND (state = 'waiting' OR created_at > sqlc.arg(since)::timestamptz);

-- name: QuestionInsert :one
INSERT INTO agent_questions (project_id, agent, asker, owner, question, options, issue_id, path, blocked, hidden, created_at, expires_at)
VALUES (sqlc.arg(project_id), sqlc.arg(agent), sqlc.narg(asker), sqlc.arg(owner), sqlc.arg(question), sqlc.arg(options), sqlc.narg(issue_id),
    sqlc.arg(path), sqlc.arg(blocked), sqlc.arg(hidden), sqlc.arg(created_at), sqlc.arg(expires_at))
RETURNING id;

-- name: QuestionList :many
-- Lo que espera primero (antes lo que tiene parado a un agente, y lo más antiguo); después lo cerrado, lo más reciente arriba.
-- Con `id`, solo esa.
SELECT q.id, q.agent, q.asker, q.owner, q.question, q.options, q.path, q.blocked, q.hidden, q.state, q.answer,
    q.created_at, q.expires_at, q.closed_at,
    COALESCE(i.number, 0)::integer AS number, COALESCE(u.handle::text, '')::text AS answered_handle
FROM agent_questions q
LEFT JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
LEFT JOIN users u ON u.id = q.answered_by
WHERE q.project_id = sqlc.arg(project_id)
  AND (sqlc.narg(id)::uuid IS NULL OR q.id = sqlc.narg(id)::uuid)
  AND (sqlc.arg(agent)::text = '' OR lower(q.agent) = lower(sqlc.arg(agent)::text))
ORDER BY (q.state <> 'waiting'), (q.state = 'waiting' AND q.blocked) DESC,
    (CASE WHEN q.state = 'waiting' THEN q.created_at END), q.created_at DESC
LIMIT sqlc.arg(max_rows);

-- name: QuestionAnswer :execrows
UPDATE agent_questions SET state = 'answered', answer = sqlc.arg(answer), answered_by = sqlc.arg(answered_by)::uuid, closed_at = sqlc.arg(now)::timestamptz
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'waiting';

-- name: QuestionWithdraw :execrows
UPDATE agent_questions SET state = 'withdrawn', closed_at = sqlc.arg(now)::timestamptz
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'waiting';

-- name: QuestionsExpire :exec
-- Caduca lo que pasó su plazo y da por hechos sus avisos. Sin `project_id`, en toda la instalación.
WITH gone AS (
    UPDATE agent_questions SET state = 'expired', closed_at = sqlc.arg(now)::timestamptz
    WHERE state = 'waiting' AND expires_at <= sqlc.arg(now)::timestamptz
      AND (sqlc.narg(project_id)::uuid IS NULL OR project_id = sqlc.narg(project_id)::uuid)
    RETURNING id, project_id
)
UPDATE notifications n SET state = 'hecha', done_at = now() FROM gone
WHERE n.project_id = gone.project_id AND n.kind = 'pregunta' AND n.subject = 'pregunta ' || gone.id::text AND n.state <> 'hecha';

-- name: QuestionNoticesDone :exec
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'pregunta' AND subject = sqlc.arg(subject)::text AND state <> 'hecha';

-- name: QuestionHoldLease :exec
-- Mientras espera respuesta, el issue que tomó de la cola no se le va a otro.
UPDATE issue_queue SET expires_at = GREATEST(expires_at, sqlc.arg(until)::timestamptz)
WHERE issue_id = sqlc.arg(issue_id) AND holder_user = sqlc.arg(holder_user)::uuid AND lower(holder) = lower(sqlc.arg(holder)::text);

-- name: QuestionReleaseLease :exec
-- Respondida o retirada la última que lo tenía parado, el plazo vuelve al de siempre.
UPDATE issue_queue q SET expires_at = LEAST(q.expires_at, sqlc.arg(until)::timestamptz)
FROM agent_questions a
WHERE a.id = sqlc.arg(id) AND a.blocked AND q.issue_id = a.issue_id AND q.holder <> '' AND lower(q.holder) = lower(a.agent)
  AND NOT EXISTS (SELECT 1 FROM agent_questions o WHERE o.issue_id = a.issue_id AND o.id <> a.id AND o.state = 'waiting' AND o.blocked);

-- name: QuestionProjectsWaiting :many
-- De los proyectos dados, los que tienen alguna pregunta esperando (la página /preguntas).
SELECT DISTINCT project_id FROM agent_questions
WHERE project_id = ANY(sqlc.arg(projects)::uuid[]) AND state = 'waiting' AND expires_at > sqlc.arg(now)::timestamptz;

-- name: QuestionsWaitingAcross :many
-- Lo que esa persona puede contestar en sus proyectos: lo de sus agentes y los de las organizaciones que son suyas, y todo lo
-- de los proyectos que gestiona. `projects` son solo proyectos donde es miembro (lo comprueba quien llama). Lo suyo primero,
-- y en cada grupo antes lo que tiene parado a un agente, y lo más antiguo.
SELECT x.id, x.project_id, x.agent, x.owner, x.question, x.options, x.path, x.blocked, x.hidden, x.created_at, x.expires_at,
    x.number, x.mine
FROM (
    SELECT q.id, q.project_id, q.agent, q.owner, q.question, q.options, q.path, q.blocked, q.hidden, q.created_at, q.expires_at,
        COALESCE(i.number, 0)::integer AS number,
        (q.owner = sqlc.arg(user_id)::uuid
            OR q.owner IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner'))::boolean AS mine
    FROM agent_questions q
    LEFT JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
    WHERE q.project_id = ANY(sqlc.arg(projects)::uuid[]) AND q.state = 'waiting' AND q.expires_at > sqlc.arg(now)::timestamptz
) x
WHERE x.mine OR x.project_id = ANY(sqlc.arg(manages)::uuid[])
ORDER BY x.mine DESC, x.blocked DESC, x.created_at
LIMIT sqlc.arg(max_rows)::int;
