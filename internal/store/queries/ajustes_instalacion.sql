-- Ajustes de la instalación (tabla instance_settings), cambiados desde /admin.

-- name: GetInstanceSetting :one
SELECT value FROM instance_settings WHERE key = $1;

-- name: SetInstanceSetting :exec
INSERT INTO instance_settings (key, value, updated_by) VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now();
