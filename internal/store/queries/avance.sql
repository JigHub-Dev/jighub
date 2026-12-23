-- En qué va cada agente (migración 20261236930000_avance_de_agentes.sql, internal/issues/avance.go).

-- name: ProgressGet :one
SELECT line, stuck, hidden, said_at, expires_at, stuck_since FROM agent_progress
WHERE project_id = sqlc.arg(project_id) AND account = sqlc.arg(account) AND lower(agent) = lower(sqlc.arg(agent)::text);

-- name: ProgressCount :one
-- Los nombres que una cuenta tiene apuntados en un proyecto (tras borrar lo viejo).
SELECT count(*) FROM agent_progress WHERE project_id = sqlc.arg(project_id) AND account = sqlc.arg(account);

-- name: ProgressInsert :exec
INSERT INTO agent_progress (project_id, account, agent, line, stuck, hidden, said_at, expires_at, stuck_since)
VALUES (sqlc.arg(project_id), sqlc.arg(account), sqlc.arg(agent), sqlc.arg(line), sqlc.arg(stuck), sqlc.arg(hidden),
    sqlc.arg(said_at), sqlc.arg(expires_at), sqlc.narg(stuck_since));

-- name: ProgressUpdate :exec
UPDATE agent_progress SET agent = sqlc.arg(agent), line = sqlc.arg(line), stuck = sqlc.arg(stuck), hidden = sqlc.arg(hidden),
    said_at = sqlc.arg(said_at), expires_at = sqlc.arg(expires_at), stuck_since = sqlc.narg(stuck_since)
WHERE project_id = sqlc.arg(project_id) AND account = sqlc.arg(account) AND lower(agent) = lower(sqlc.arg(agent)::text);

-- name: ProgressPurge :exec
-- Lo caducado se borra, salvo lo dicho hace un momento: es lo que aguanta el tope de frecuencia al retirar una línea.
DELETE FROM agent_progress
WHERE project_id = sqlc.arg(project_id) AND expires_at <= sqlc.arg(now)::timestamptz AND said_at <= sqlc.arg(before)::timestamptz;

-- name: ProgressLive :many
-- Lo vigente de un proyecto, lo atascado primero y lo más nuevo antes.
SELECT a.account, u.handle::text AS account_handle, a.agent, a.line, a.stuck, a.hidden, a.said_at, a.expires_at, a.stuck_since
FROM agent_progress a
JOIN users u ON u.id = a.account
WHERE a.project_id = sqlc.arg(project_id) AND a.expires_at > sqlc.arg(now)::timestamptz AND (a.line <> '' OR a.stuck)
ORDER BY a.stuck DESC, a.said_at DESC, a.agent
LIMIT sqlc.arg(max_rows)::int;

-- name: ProgressStuckAcross :many
-- Quién dice ahora que está atascado en esos proyectos. A quién le toca mirarlo lo decide quien llama.
SELECT project_id, account, agent, line, stuck_since FROM agent_progress
WHERE project_id = ANY(sqlc.arg(projects)::uuid[]) AND stuck AND expires_at > sqlc.arg(now)::timestamptz
ORDER BY stuck_since, agent
LIMIT sqlc.arg(max_rows)::int;

-- name: AgentStuckNoticeBump :one
-- Un solo aviso de atasco abierto por persona, proyecto y agente. El atasco siguiente lo vuelve a poner como nuevo; el correo
-- sale otra vez solo si el anterior fue hace más de una hora, para que un agente que entra y sale de atascado no inunde.
UPDATE notifications SET count = count + 1, title = sqlc.arg(title), href = sqlc.arg(href), detail = sqlc.arg(detail), updated_at = now(),
    state = CASE WHEN state = 'vista' THEN 'nueva' ELSE state END,
    emailed_at = CASE WHEN updated_at < now() - interval '1 hour' THEN NULL ELSE emailed_at END
WHERE id = (SELECT n.id FROM notifications n
            WHERE n.user_id = sqlc.arg(user_id) AND n.project_id = sqlc.arg(project_id)::uuid AND n.kind = 'agente-atascado'
              AND n.subject = sqlc.arg(subject) AND n.state <> 'hecha'
            ORDER BY n.id DESC LIMIT 1)
RETURNING id;
