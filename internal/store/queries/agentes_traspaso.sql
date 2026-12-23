-- name: ExpireAgentTransfers :exec
UPDATE agent_transfers SET outcome = 'expired', closed_at = now() WHERE agent_id = $1 AND outcome = '' AND expires_at <= now();

-- name: CreateAgentTransfer :one
INSERT INTO agent_transfers (agent_id, from_user, to_user, expires_at) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: CountAgentTransfersSent :one
SELECT count(*)::int FROM agent_transfers WHERE from_user = sqlc.arg(from_user) AND created_at > sqlc.arg(since)::timestamptz;

-- name: CountAgentTransfersTo :one
SELECT count(*)::int FROM agent_transfers WHERE to_user = sqlc.arg(to_user) AND outcome = '' AND expires_at > now();

-- name: GetPendingAgentTransfer :one
-- La que hay sin contestar sobre un agente, con a quién se le pidió.
SELECT t.id, t.from_user, t.to_user, u.handle AS to_handle, t.expires_at
FROM agent_transfers t JOIN users u ON u.id = t.to_user
WHERE t.agent_id = $1 AND t.outcome = '' AND t.expires_at > now();

-- name: GetAgentTransferTo :one
SELECT * FROM agent_transfers WHERE id = sqlc.arg(id) AND to_user = sqlc.arg(to_user) AND outcome = '' AND expires_at > now();

-- name: ListAgentTransfersTo :many
-- Las que esperan la respuesta de una persona. Con un bloqueo de por medio no le llegan.
SELECT t.id, a.handle AS agent_handle, a.display_name AS agent_name, f.handle AS from_handle, t.expires_at
FROM agent_transfers t
JOIN users a ON a.id = t.agent_id AND a.disabled_at IS NULL AND a.deleted_at IS NULL AND a.responsible_user_id = t.from_user
JOIN users f ON f.id = t.from_user AND f.disabled_at IS NULL AND f.deleted_at IS NULL
WHERE t.to_user = $1 AND t.outcome = '' AND t.expires_at > now()
  AND NOT EXISTS (SELECT 1 FROM user_blocks b WHERE (b.blocker_id = t.to_user AND b.blocked_id = t.from_user)
                                              OR (b.blocker_id = t.from_user AND b.blocked_id = t.to_user))
ORDER BY t.created_at;

-- name: CloseAgentTransfer :execrows
UPDATE agent_transfers SET outcome = sqlc.arg(outcome)::text, closed_at = now() WHERE id = sqlc.arg(id) AND outcome = '';

-- name: WithdrawQuestionsOnAgentTransfer :exec
-- Lo que preguntó esperaba respuesta de quien respondía antes: no le puede seguir dando instrucciones.
UPDATE agent_questions SET state = 'withdrawn', closed_at = now() WHERE asker = sqlc.arg(agent)::uuid AND state = 'waiting';

-- name: DropErrandsOnAgentTransfer :exec
-- Los recados sin leer eran de quien respondía antes (o de quien gestiona, escritos para su agente): no le llegan a la nueva.
DELETE FROM agent_errands WHERE account = sqlc.arg(agent)::uuid AND read_at IS NULL;

-- name: LockAgentForTransfer :one
SELECT * FROM users WHERE id = $1 AND kind = 'agent' FOR NO KEY UPDATE;

-- name: SetAgentResponsibleUser :execrows
-- El perfil vuelve a privado: publicarlo lo decide quien responde ahora.
UPDATE users SET responsible_user_id = sqlc.arg(person)::uuid, agent_public = false, updated_at = now()
WHERE id = sqlc.arg(id) AND kind = 'agent' AND responsible_user_id = sqlc.arg(previous)::uuid;

-- Lo que el agente tenía en organizaciones donde su nueva responsable no está se quita.
-- name: DropAgentTeamsOutside :exec
DELETE FROM team_members t WHERE t.user_id = sqlc.arg(agent)::uuid
  AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = t.org_id AND m.user_id = sqlc.arg(person)::uuid);

-- name: DropAgentProjectRolesOutside :execrows
DELETE FROM project_roles r WHERE r.user_id = sqlc.arg(agent)::uuid
  AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = r.org_id AND m.user_id = sqlc.arg(person)::uuid);

-- name: DropAgentOrgsOutside :exec
DELETE FROM org_members a WHERE a.user_id = sqlc.arg(agent)::uuid
  AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = a.org_id AND m.user_id = sqlc.arg(person)::uuid);

-- name: MisDatosTraspasosDeAgentes :one
-- Para «Descargar tus datos»: lo que pidió y lo que le pidieron.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT a.handle AS agente, CASE WHEN x.from_user = sqlc.arg(user_id)::uuid THEN 'pedido por ti' ELSE 'pedido a ti' END AS direccion,
           x.created_at AS pedido, x.expires_at AS vence, x.closed_at AS cerrado, x.outcome AS resultado
    FROM agent_transfers x JOIN users a ON a.id = x.agent_id
    WHERE x.from_user = sqlc.arg(user_id)::uuid OR x.to_user = sqlc.arg(user_id)::uuid ORDER BY x.created_at
) t;
