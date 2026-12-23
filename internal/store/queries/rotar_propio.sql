-- El token que cambia su propio secreto (internal/tokens/rotar_propio.go).

-- Copia la fila con otra cadena: mismos permisos, proyectos, emisor, fecha de emisión y vencimiento. Quien llama ya revocó la
-- vieja en la misma transacción.
-- name: RotateTokenSecret :one
INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, project_ids, created_by, created_at, expires_at, rotated_from, deploy_environments)
SELECT t.user_id, t.name, sqlc.arg(prefix)::text, sqlc.arg(token_hash)::bytea, t.permissions, t.project_ids, t.created_by,
       t.created_at, t.expires_at, t.id, t.deploy_environments
  FROM api_tokens t WHERE t.id = sqlc.arg(id)::uuid AND t.expires_at > now()
RETURNING *;

-- name: MoveTokenReferences :exec
WITH reglas AS (
    UPDATE automation_rules SET token_ref = sqlc.arg(ahora)::uuid WHERE token_ref = sqlc.arg(antes)::uuid
), repetidos AS (
    UPDATE recurring_issues SET token_ref = sqlc.arg(ahora)::uuid WHERE token_ref = sqlc.arg(antes)::uuid
), filtros AS (
    UPDATE issue_filter_alerts SET token_ref = sqlc.arg(ahora)::uuid WHERE token_ref = sqlc.arg(antes)::uuid
), busquedas AS (
    UPDATE code_searches SET token_ref = sqlc.arg(ahora)::uuid WHERE token_ref = sqlc.arg(antes)::uuid
), sso AS (
    UPDATE sso_token_authorizations SET token_id = sqlc.arg(ahora)::uuid WHERE token_id = sqlc.arg(antes)::uuid
), uniones AS (
    UPDATE proposal_auto_merges SET token_id = sqlc.arg(ahora)::uuid WHERE token_id = sqlc.arg(antes)::uuid
), traslados AS (
    UPDATE proposal_backports SET token_id = sqlc.arg(ahora)::uuid WHERE token_id = sqlc.arg(antes)::uuid
), retenidas AS (
    UPDATE proposal_held_merges SET token_id = sqlc.arg(ahora)::uuid WHERE token_id = sqlc.arg(antes)::uuid
), veredictos AS (
    UPDATE proposal_verdicts SET token_id = sqlc.arg(ahora)::uuid WHERE token_id = sqlc.arg(antes)::uuid
), origen AS (
    UPDATE proposals SET origin_token_id = sqlc.arg(ahora)::uuid WHERE origin_token_id = sqlc.arg(antes)::uuid
)
SELECT 1;
