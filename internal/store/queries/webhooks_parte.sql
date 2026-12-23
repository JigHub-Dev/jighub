-- El parte diario en el chat (internal/webhooks/diario.go).

-- Con hour nulo se apaga. passed es el día de hoy cuando la hora pedida ya pasó: el primero sale mañana. Encenderlo desde
-- apagado olvida hasta dónde se había contado.
-- name: SetWebhookDaily :one
UPDATE webhooks SET daily_hour = sqlc.narg(hour), daily_zone = sqlc.arg(zone), daily_by = sqlc.narg(set_by),
    daily_day = CASE WHEN sqlc.arg(passed)::text <> '' THEN sqlc.arg(passed)::text ELSE daily_day END,
    daily_at = CASE WHEN daily_hour IS NULL THEN NULL ELSE daily_at END, updated_at = now()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ListDailyWebhooks :many
SELECT * FROM webhooks
WHERE daily_hour IS NOT NULL AND active AND paused_at IS NULL AND id > sqlc.arg(after)::uuid
ORDER BY id
LIMIT sqlc.arg(max_rows);

-- Reclama el día: quien llega segundo no toca ninguna fila y no envía.
-- name: ClaimWebhookDaily :execrows
UPDATE webhooks SET daily_day = sqlc.arg(day), daily_at = sqlc.arg(at)
WHERE id = sqlc.arg(id) AND daily_hour IS NOT NULL AND daily_day <> sqlc.arg(day);
