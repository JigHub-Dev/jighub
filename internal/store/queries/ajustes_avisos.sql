-- Ajustes de avisos por la API (internal/api/ajustes_avisos.go). No escribe la dirección de correo: esa cambia solo por su
-- camino, con confirmación.

-- name: SaveNotifySettings :exec
INSERT INTO notification_prefs (user_id, email_immediate, digest, email_off_kinds) VALUES ($1, $2, $3, COALESCE(sqlc.arg(email_off_kinds)::text[], '{}'))
ON CONFLICT (user_id) DO UPDATE SET email_immediate = EXCLUDED.email_immediate, digest = EXCLUDED.digest,
    email_off_kinds = EXCLUDED.email_off_kinds, updated_at = now();
