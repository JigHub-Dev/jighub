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
INSERT INTO agent_questions (project_id, agent, asker, owner, question, options, issue_id, path, blocked, hidden, fallback, created_at, expires_at)
VALUES (sqlc.arg(project_id), sqlc.arg(agent), sqlc.narg(asker), sqlc.arg(owner), sqlc.arg(question), sqlc.arg(options), sqlc.narg(issue_id),
    sqlc.arg(path), sqlc.arg(blocked), sqlc.arg(hidden), sqlc.arg(fallback), sqlc.arg(created_at), sqlc.arg(expires_at))
RETURNING id;

-- name: QuestionList :many
-- Lo que espera primero (antes lo que tiene parado a un agente, y lo más antiguo); después lo cerrado, lo más reciente arriba.
-- Con `id`, solo esa; con `on_issue`, solo las contestadas sobre ese issue.
SELECT q.id, q.agent, q.asker, q.owner, q.question, q.options, q.path, q.blocked, q.hidden, q.state, q.answer,
    q.created_at, q.expires_at, q.closed_at, q.fallback, q.reviewed_at,
    COALESCE(i.number, 0)::integer AS number, COALESCE(u.handle::text, '')::text AS answered_handle
FROM agent_questions q
LEFT JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
LEFT JOIN users u ON u.id = q.answered_by
WHERE q.project_id = sqlc.arg(project_id)
  AND (sqlc.narg(id)::uuid IS NULL OR q.id = sqlc.narg(id)::uuid)
  AND (sqlc.arg(agent)::text = '' OR lower(q.agent) = lower(sqlc.arg(agent)::text))
  AND (sqlc.arg(on_issue)::integer = 0 OR (i.number = sqlc.arg(on_issue)::integer AND q.answer <> ''))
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
-- Caduca lo que pasó su plazo. Sin `project_id`, en toda la instalación. Los avisos de la que no anunció nada se dan por
-- hechos; los de la que dijo qué haría vuelven como nuevos (y salen otra vez por correo): el agente siguió sin respuesta y la
-- persona tiene que verlo. Sin opciones en `detail`: lo que queda es corregirlo en la web.
WITH gone AS (
    UPDATE agent_questions SET state = 'expired', closed_at = sqlc.arg(now)::timestamptz
    WHERE state = 'waiting' AND expires_at <= sqlc.arg(now)::timestamptz
      AND (sqlc.narg(project_id)::uuid IS NULL OR project_id = sqlc.narg(project_id)::uuid)
    RETURNING id, project_id, agent, question, fallback
),
proceeded AS (
    UPDATE notifications m SET
        title = left(gone.agent || ' siguió sin tu respuesta: ' || replace(gone.fallback, E'\n', ' '), 200),
        body = gone.question || E'\n\nNadie contestó a tiempo. Dijo que haría esto (puedes corregirlo):\n' || gone.fallback,
        detail = m.detail - 'opciones', state = 'nueva', done_at = NULL, seen_at = NULL, snoozed_until = NULL, emailed_at = NULL,
        updated_at = now()
    FROM gone
    WHERE gone.fallback <> '' AND m.project_id = gone.project_id AND m.kind = 'pregunta' AND m.subject = 'pregunta ' || gone.id::text
)
UPDATE notifications n SET state = 'hecha', done_at = now() FROM gone
WHERE gone.fallback = '' AND n.project_id = gone.project_id AND n.kind = 'pregunta' AND n.subject = 'pregunta ' || gone.id::text
  AND n.state <> 'hecha';

-- name: QuestionCorrect :execrows
-- Una persona corrige lo que el agente hizo sin respuesta. La pregunta sigue como vencida: la corrección llegó tarde.
UPDATE agent_questions SET answer = sqlc.arg(answer), answered_by = sqlc.arg(by_user)::uuid,
    reviewed_by = sqlc.arg(by_user)::uuid, reviewed_at = sqlc.arg(now)::timestamptz
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'expired' AND fallback <> '' AND answer = '';

-- name: QuestionReview :execrows
-- Una persona da por visto que el agente siguió con lo anunciado. No es una respuesta ni una aprobación.
UPDATE agent_questions SET reviewed_by = sqlc.arg(by_user)::uuid, reviewed_at = sqlc.arg(now)::timestamptz
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'expired' AND fallback <> '' AND reviewed_at IS NULL;

-- name: QuestionProjectsProceeded :many
-- De los proyectos dados, los que tienen alguna que siguió sin respuesta y nadie ha mirado.
SELECT DISTINCT project_id FROM agent_questions
WHERE project_id = ANY(sqlc.arg(projects)::uuid[]) AND state = 'expired' AND fallback <> '' AND reviewed_at IS NULL
  AND closed_at > sqlc.arg(since)::timestamptz;

-- name: QuestionsProceededAcross :many
-- Las que siguieron sin respuesta y nadie ha mirado, para quien podía contestarlas (la misma regla que
-- QuestionsWaitingAcross). `projects` son solo proyectos donde es miembro (lo comprueba quien llama).
SELECT x.id, x.project_id, x.agent, x.owner, x.question, x.options, x.path, x.blocked, x.hidden, x.created_at, x.expires_at,
    x.closed_at, x.fallback, x.number, x.mine
FROM (
    SELECT q.id, q.project_id, q.agent, q.owner, q.question, q.options, q.path, q.blocked, q.hidden, q.created_at, q.expires_at,
        q.closed_at, q.fallback, COALESCE(i.number, 0)::integer AS number,
        (q.owner = sqlc.arg(user_id)::uuid
            OR q.owner IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner'))::boolean AS mine
    FROM agent_questions q
    LEFT JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
    WHERE q.project_id = ANY(sqlc.arg(projects)::uuid[]) AND q.state = 'expired' AND q.fallback <> '' AND q.reviewed_at IS NULL
      AND q.closed_at > sqlc.arg(since)::timestamptz
) x
WHERE x.mine OR x.project_id = ANY(sqlc.arg(manages)::uuid[])
ORDER BY x.mine DESC, x.closed_at
LIMIT sqlc.arg(max_rows)::int;

-- name: QuestionDelete :execrows
-- Eliminarla para siempre (issues.Service.EraseQuestion): la fila con lo que preguntó el agente y lo que se le respondió.
DELETE FROM agent_questions WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: QuestionNoticesDelete :exec
-- Sus avisos llevan el texto en el título y el cuerpo: al eliminarla se van con ella.
DELETE FROM notifications
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'pregunta' AND subject = sqlc.arg(subject)::text;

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
    x.fallback, x.number, x.mine
FROM (
    SELECT q.id, q.project_id, q.agent, q.owner, q.question, q.options, q.path, q.blocked, q.hidden, q.created_at, q.expires_at,
        q.fallback, COALESCE(i.number, 0)::integer AS number,
        (q.owner = sqlc.arg(user_id)::uuid
            OR q.owner IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner'))::boolean AS mine
    FROM agent_questions q
    LEFT JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
    WHERE q.project_id = ANY(sqlc.arg(projects)::uuid[]) AND q.state = 'waiting' AND q.expires_at > sqlc.arg(now)::timestamptz
) x
WHERE x.mine OR x.project_id = ANY(sqlc.arg(manages)::uuid[])
ORDER BY x.mine DESC, x.blocked DESC, x.created_at
LIMIT sqlc.arg(max_rows)::int;

-- name: OldestQuestionSince :one
-- La más vieja de las que cuentan para el tope de 24 horas de un responsable.
SELECT created_at FROM agent_questions
WHERE project_id = sqlc.arg(project_id) AND owner = sqlc.arg(owner)::uuid AND created_at > sqlc.arg(since)::timestamptz
ORDER BY created_at LIMIT 1;

-- name: QuestionSettingsGet :one
SELECT ttl_hours, per_agent, per_owner, per_project, per_day_owner FROM agent_question_settings WHERE project_id = sqlc.arg(project_id);

-- name: QuestionSettingsPut :exec
INSERT INTO agent_question_settings (project_id, ttl_hours, per_agent, per_owner, per_project, per_day_owner)
VALUES (sqlc.arg(project_id), sqlc.arg(ttl_hours), sqlc.arg(per_agent), sqlc.arg(per_owner), sqlc.arg(per_project), sqlc.arg(per_day_owner))
ON CONFLICT (project_id) DO UPDATE SET
    ttl_hours = EXCLUDED.ttl_hours, per_agent = EXCLUDED.per_agent, per_owner = EXCLUDED.per_owner,
    per_project = EXCLUDED.per_project, per_day_owner = EXCLUDED.per_day_owner, updated_at = now();
