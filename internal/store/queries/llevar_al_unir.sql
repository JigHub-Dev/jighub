-- «Llevar al unirse» (internal/llevar/alunir.go).

-- name: UpsertProposalBackport :exec
-- Pedirlo otra vez es pedirlo de nuevo: vuelve a esperar, con quien lo pide ahora.
INSERT INTO proposal_backports (proposal_id, project_id, trunk, requested_by, token_id, session_id, grant_id, app_scope)
VALUES (sqlc.arg(proposal_id), sqlc.arg(project_id), sqlc.arg(trunk), sqlc.arg(requested_by), sqlc.narg(token_id),
        sqlc.narg(session_id), sqlc.narg(grant_id), sqlc.narg(app_scope))
ON CONFLICT (proposal_id, trunk) DO UPDATE SET requested_by = EXCLUDED.requested_by, token_id = EXCLUDED.token_id,
    session_id = EXCLUDED.session_id, grant_id = EXCLUDED.grant_id, app_scope = EXCLUDED.app_scope,
    state = 'waiting', as_tx = NULL, reason = '', approval = '', tries = 0, retry_at = NULL, created_at = now(), updated_at = now();

-- name: ListProposalBackports :many
SELECT b.proposal_id, b.project_id, b.trunk, b.requested_by, b.token_id, b.session_id, b.grant_id, b.app_scope, b.state, b.as_tx,
       b.reason, b.approval, b.tries, b.retry_at, b.created_at, b.updated_at, u.handle AS requested_handle
FROM proposal_backports b
JOIN users u ON u.id = b.requested_by
WHERE b.proposal_id = sqlc.arg(proposal_id)
ORDER BY b.trunk;

-- name: SetProposalBackport :execrows
-- Solo esa petición y solo si aún esperaba: dos trabajos a la vez no la cuentan dos veces.
UPDATE proposal_backports SET state = sqlc.arg(state), as_tx = sqlc.narg(as_tx), reason = sqlc.arg(reason),
    approval = sqlc.arg(approval), retry_at = NULL, updated_at = now()
WHERE proposal_id = sqlc.arg(proposal_id) AND trunk = sqlc.arg(trunk) AND created_at = sqlc.arg(created_at) AND state = 'waiting';

-- name: DelayProposalBackport :execrows
-- La puerta del destino está cerrada: sigue esperando, con el motivo, y se vuelve a probar con una espera que se dobla.
UPDATE proposal_backports SET reason = sqlc.arg(reason), tries = tries + 1,
    retry_at = now() + LEAST(interval '10 minutes' * power(2, tries), interval '12 hours'), updated_at = now()
WHERE proposal_id = sqlc.arg(proposal_id) AND trunk = sqlc.arg(trunk) AND created_at = sqlc.arg(created_at) AND state = 'waiting';

-- name: SettleHeldProposalBackport :execrows
-- Lo retenido ya tiene respuesta de jig (o sigue sin ella y solo se apunta que se miró, para el barrido).
UPDATE proposal_backports SET state = sqlc.arg(state), as_tx = sqlc.narg(as_tx), reason = sqlc.arg(reason), updated_at = now()
WHERE proposal_id = sqlc.arg(proposal_id) AND trunk = sqlc.arg(trunk) AND created_at = sqlc.arg(created_at) AND state = 'held';

-- name: DeleteProposalBackport :execrows
-- Lo que ya entró o espera la aprobación de una zona no se quita: es historia de jig.
DELETE FROM proposal_backports
WHERE proposal_id = sqlc.arg(proposal_id) AND trunk = sqlc.arg(trunk) AND state IN ('waiting', 'failed');

-- name: ListStuckProposalBackports :many
-- De propuestas ya unidas: lo que sigue esperando sin que nadie lo haya movido (su trabajo se perdió), lo frenado al que ya le
-- toca y lo retenido, para ver si se aprobó o se rechazó.
SELECT DISTINCT b.project_id, p.number
FROM proposal_backports b
JOIN proposals p ON p.id = b.proposal_id
WHERE p.state = 'merged'
  AND (b.state = 'waiting' AND COALESCE(b.retry_at <= now(), b.updated_at < now() - interval '30 minutes')
    OR b.state = 'held' AND b.updated_at < now() - interval '30 minutes')
LIMIT 200;
