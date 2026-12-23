-- Recados a agentes (migración 20261236620000_recados.sql, internal/issues/recados.go). «Pendiente»: sin acuse y sin caducar.

-- name: ErrandCounts :one
SELECT count(*) AS total,
    count(*) FILTER (WHERE account = sqlc.arg(account)::uuid AND lower(agent) = lower(sqlc.arg(agent)::text)) AS by_agent,
    count(*) FILTER (WHERE author = sqlc.arg(author)::uuid) AS by_author
FROM agent_errands
WHERE project_id = sqlc.arg(project_id) AND read_at IS NULL AND expires_at > sqlc.arg(now)::timestamptz;

-- name: ErrandInsert :one
INSERT INTO agent_errands (project_id, account, agent, issue_number, body, hidden, author, author_name, relation, via_token,
    created_at, expires_at)
VALUES (sqlc.arg(project_id), sqlc.arg(account), sqlc.arg(agent), sqlc.narg(issue_number), sqlc.arg(body), sqlc.arg(hidden),
    sqlc.narg(author), sqlc.arg(author_name), sqlc.arg(relation), sqlc.arg(via_token), sqlc.arg(created_at), sqlc.arg(expires_at))
RETURNING id;

-- name: ErrandList :many
-- Las de un proyecto, las nuevas primero; con `id`, solo esa. Quién puede ver cada una lo decide quien llama.
SELECT e.id, e.project_id, e.account, e.agent, e.issue_number, e.body, e.hidden, e.author, e.author_name, e.relation,
    e.via_token, e.created_at, e.expires_at, e.delivered_at, e.read_at, u.handle::text AS account_handle
FROM agent_errands e
JOIN users u ON u.id = e.account
WHERE e.project_id = sqlc.arg(project_id) AND (sqlc.narg(id)::uuid IS NULL OR e.id = sqlc.narg(id)::uuid)
ORDER BY e.created_at DESC, e.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ErrandDue :one
-- Cuántos le toca recibir ya: sin acuse, sin caducar y no entregados desde `before`. Se mira en cada petición de un agente.
SELECT count(*) FROM agent_errands
WHERE account = ANY(sqlc.arg(accounts)::uuid[]) AND lower(agent) = lower(sqlc.arg(agent)::text) AND read_at IS NULL
  AND expires_at > sqlc.arg(now)::timestamptz AND (sent_at IS NULL OR sent_at <= sqlc.arg(before)::timestamptz);

-- name: ErrandPending :many
-- Los de un agente, de todos sus proyectos, los antiguos primero. Con `before` en el futuro, también los recién entregados.
SELECT e.id, e.project_id, e.account, e.agent, e.issue_number, e.body, e.hidden, e.author, e.author_name, e.relation,
    e.via_token, e.created_at, e.expires_at, e.delivered_at, e.read_at, u.handle::text AS account_handle
FROM agent_errands e
JOIN users u ON u.id = e.account
WHERE e.account = ANY(sqlc.arg(accounts)::uuid[]) AND lower(e.agent) = lower(sqlc.arg(agent)::text) AND e.read_at IS NULL
  AND e.expires_at > sqlc.arg(now)::timestamptz AND (e.sent_at IS NULL OR e.sent_at <= sqlc.arg(before)::timestamptz)
ORDER BY e.created_at, e.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ErrandDelivered :exec
UPDATE agent_errands SET delivered_at = coalesce(delivered_at, sqlc.arg(now)::timestamptz), sent_at = sqlc.arg(now)::timestamptz
WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: ErrandMine :one
-- Uno de este agente, leído o no. Es la única forma de llegar a un recado desde su lado.
SELECT id, project_id, author, read_at, expires_at FROM agent_errands
WHERE id = sqlc.arg(id) AND account = ANY(sqlc.arg(accounts)::uuid[]) AND lower(agent) = lower(sqlc.arg(agent)::text);

-- name: ErrandRead :execrows
UPDATE agent_errands SET read_at = sqlc.arg(now)::timestamptz,
    delivered_at = coalesce(delivered_at, sqlc.arg(now)::timestamptz)
WHERE id = sqlc.arg(id) AND read_at IS NULL;

-- name: ErrandDelete :execrows
DELETE FROM agent_errands WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: ErrandPurge :exec
-- De lo leído o caducado se guardan los `keep` más nuevos.
DELETE FROM agent_errands WHERE id IN (
    SELECT d.id FROM agent_errands d
    WHERE d.project_id = sqlc.arg(project_id) AND (d.read_at IS NOT NULL OR d.expires_at <= sqlc.arg(now)::timestamptz)
    ORDER BY d.created_at DESC, d.id
    OFFSET sqlc.arg(keep)::int
);

-- name: ErrandIssueHolder :one
-- Quien tiene tomado ahora ese issue de la cola.
SELECT c.holder, c.holder_user FROM issue_queue c
JOIN issues i ON i.id = c.issue_id
WHERE i.project_id = sqlc.arg(project_id) AND i.number = sqlc.arg(number) AND c.holder <> ''
  AND c.expires_at > sqlc.arg(now)::timestamptz;

-- name: ErrandNameAccounts :many
-- Las cuentas que han trabajado en el proyecto con ese nombre suelto (sin cuenta de agente propia).
SELECT DISTINCT n.account::uuid AS account FROM (
    SELECT c.holder_user AS account FROM issue_queue c WHERE c.project_id = sqlc.arg(project_id) AND lower(c.holder) = lower(sqlc.arg(agent)::text)
    UNION ALL
    SELECT s.user_id FROM issue_queue_askers s WHERE s.project_id = sqlc.arg(project_id) AND lower(s.agent) = lower(sqlc.arg(agent)::text)
    UNION ALL
    SELECT q.asker FROM agent_questions q WHERE q.project_id = sqlc.arg(project_id) AND lower(q.agent) = lower(sqlc.arg(agent)::text)
    UNION ALL
    SELECT p.user_id FROM path_intents p WHERE p.project_id = sqlc.arg(project_id) AND lower(p.agent) = lower(sqlc.arg(agent)::text)
    UNION ALL
    SELECT a.account FROM agent_progress a WHERE a.project_id = sqlc.arg(project_id) AND lower(a.agent) = lower(sqlc.arg(agent)::text)
    UNION ALL
    SELECT l.user_id FROM jig_name_links l WHERE l.org_id = sqlc.arg(org_id) AND l.name = lower(sqlc.arg(agent)::text)
) n
WHERE n.account IS NOT NULL
LIMIT 20;
