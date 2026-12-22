-- «Confirma que eres tú» (internal/auth/confirmar.go): el estado vive en la sesión.

-- name: GetSessionConfirmation :one
SELECT confirmed_at, confirmed_method FROM sessions WHERE token_hash = $1 AND user_id = $2 AND expires_at > now() AND last_seen_at > now() - interval '14 days';

-- name: SetSessionConfirmed :execrows
UPDATE sessions SET confirmed_at = $3, confirmed_method = $4 WHERE token_hash = $1 AND user_id = $2 AND expires_at > now() AND last_seen_at > now() - interval '14 days';

-- Confirmar cambia el token de la sesión: el anterior (también una copia de la cookie) deja de valer.
-- name: ConfirmAndRotateSession :execrows
UPDATE sessions SET token_hash = sqlc.arg(new_token_hash), confirmed_at = sqlc.arg(confirmed_at), confirmed_method = sqlc.arg(confirmed_method)
 WHERE token_hash = sqlc.arg(token_hash) AND user_id = sqlc.arg(user_id) AND expires_at > now() AND last_seen_at > now() - interval '14 days';

-- Al dar de alta un factor más fuerte en una sesión ya confirmada, la confirmación pasa a ser de ese factor sin alargarse.
-- name: RaiseSessionConfirmation :exec
UPDATE sessions SET confirmed_method = $3 WHERE token_hash = $1 AND user_id = $2 AND confirmed_at > $4;
