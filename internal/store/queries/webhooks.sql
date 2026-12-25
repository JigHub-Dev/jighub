-- name: InsertWebhook :one
INSERT INTO webhooks (org_id, project_id, name, url, format, events, secret_sealed, secret_hint, created_by, labels, body_template, paths, trunks)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, coalesce(sqlc.arg(trunks)::text[], '{}'))
RETURNING *;

-- name: GetWebhook :one
SELECT * FROM webhooks WHERE id = $1;

-- name: ListProjectWebhooks :many
SELECT * FROM webhooks WHERE project_id = $1 ORDER BY created_at, id;

-- name: ListOrgWebhooks :many
SELECT * FROM webhooks WHERE org_id = $1 AND project_id IS NULL ORDER BY created_at, id;

-- name: LockWebhookScope :exec
-- Hasta el fin de la transacción: las altas de webhooks de un proyecto o de una organización van de una en una.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:webhooks:' || current_schema() || ':' || sqlc.arg(scope)::uuid::text, 0));

-- Los webhooks que reciben un evento de un proyecto: los del proyecto y los de toda su organización.
-- name: ListWebhooksForEvent :many
SELECT * FROM webhooks
WHERE org_id = $1 AND (project_id IS NULL OR project_id = $2) AND active AND paused_at IS NULL
ORDER BY created_at, id;

-- name: UpdateWebhook :one
UPDATE webhooks SET name = $2, url = $3, format = $4, events = $5, labels = $6, body_template = $7, paths = $8,
    trunks = coalesce(sqlc.arg(trunks)::text[], '{}'), updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetWebhookSecret :exec
-- El que se sustituye sigue firmando 24 horas, junto al nuevo, para que quien recibe cambie el suyo sin perder entregas.
UPDATE webhooks SET previous_secret_sealed = secret_sealed, previous_secret_until = now() + interval '24 hours',
    secret_sealed = $2, secret_hint = $3, updated_at = now() WHERE id = $1;

-- name: SetWebhookTelegram :one
-- El chat y el token cifrado de un webhook de Telegram; vacíos al pasar a otro formato.
UPDATE webhooks SET telegram_chat = $2, token_sealed = $3, updated_at = now() WHERE id = $1 RETURNING *;

-- Los agentes que crearon o redirigieron un webhook de organización (internal/webhooks/agentes.go).
-- name: SetWebhookAgents :exec
UPDATE webhooks SET agent_authors = sqlc.arg(agent_authors)::uuid[] WHERE id = sqlc.arg(id);

-- Los proyectos cuyo contenido puede recibir un webhook de organización: los cerrados o apartados no emiten.
-- name: ListProjectsForOrgHooks :many
SELECT * FROM projects WHERE org_id = $1 AND quarantined_at IS NULL AND restore_closed_at IS NULL ORDER BY slug;

-- name: SetWebhookActive :one
UPDATE webhooks SET active = $2, paused_at = NULL, paused_reason = '', failures = 0, updated_at = now() WHERE id = $1 RETURNING *;

-- name: PauseWebhook :execrows
UPDATE webhooks SET paused_at = now(), paused_reason = $2, updated_at = now() WHERE id = $1 AND paused_at IS NULL;

-- La dirección solo se guarda cifrada (docs/diseno/WEBHOOKS-DIRECCION-CIFRADA.md): `url` queda vacía.
-- name: SetWebhookURL :one
UPDATE webhooks SET url = '', url_sealed = $2, url_host = $3 WHERE id = $1 RETURNING *;

-- name: DeleteWebhook :exec
DELETE FROM webhooks WHERE id = $1;

-- name: BumpWebhookFailures :one
UPDATE webhooks SET failures = failures + 1 WHERE id = $1 RETURNING failures;

-- name: ResetWebhookFailures :exec
UPDATE webhooks SET failures = 0 WHERE id = $1 AND failures <> 0;

-- name: InsertDelivery :one
INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, redelivery_of, project_id)
VALUES ($1, $2, $3, $4, $5, sqlc.narg(project_id))
RETURNING *;

-- name: GetDelivery :one
SELECT * FROM webhook_deliveries WHERE id = $1;

-- Historial paginado por cursor (created_at, id) del más nuevo al más viejo.
-- name: ListDeliveries :many
SELECT * FROM webhook_deliveries
WHERE webhook_id = @webhook_id AND (created_at, id) < (@before_at::timestamptz, @before_id::uuid)
  AND (sqlc.narg(state)::text IS NULL OR state = sqlc.narg(state)::text)
  AND (sqlc.narg(event)::text IS NULL OR event_type = sqlc.narg(event)::text)
ORDER BY created_at DESC, id DESC
LIMIT @max_rows;

-- Las dadas por perdidas desde `since` cuyo evento no llegó ni está en camino a ese webhook: por evento, solo el último
-- intento. De la más vieja a la más nueva. Las pruebas (ping) no cuentan.
-- name: ListFailedDeliveries :many
SELECT d.* FROM webhook_deliveries d
WHERE d.webhook_id = @webhook_id AND d.state = 'failed' AND d.event_type <> 'ping' AND d.created_at >= @since::timestamptz
  AND NOT EXISTS (SELECT 1 FROM webhook_deliveries o
                  WHERE o.event_id = d.event_id AND o.webhook_id = d.webhook_id AND o.id <> d.id
                    AND (o.state <> 'failed' OR (o.created_at, o.id) > (d.created_at, d.id)))
ORDER BY d.created_at, d.id
LIMIT @max_rows;

-- name: RecordDeliveryAttempt :exec
-- Un comentario sin texto en la carga se vació (eliminar para siempre) quizá con este intento en vuelo: lo que el receptor
-- repita no se guarda.
UPDATE webhook_deliveries SET
    attempts = attempts + 1, state = sqlc.arg(state), status_code = sqlc.arg(status_code), error = sqlc.arg(error),
    response_excerpt = CASE WHEN event_type = 'comment.created' AND payload->'data'->>'body' IS NULL THEN '' ELSE sqlc.arg(response_excerpt)::text END,
    duration_ms = sqlc.arg(duration_ms),
    attempt_log = CASE WHEN jsonb_array_length(attempt_log) >= 12 THEN attempt_log ELSE attempt_log || sqlc.arg(entry)::jsonb END,
    last_attempt_at = now(), delivered_at = CASE WHEN sqlc.arg(state) = 'delivered' THEN now() ELSE delivered_at END
WHERE id = sqlc.arg(id);

-- name: SetDeliveryHeaders :exec
-- Las de la respuesta no se guardan si el comentario se vació (eliminar para siempre) con el intento en vuelo.
UPDATE webhook_deliveries SET headers = CASE WHEN event_type = 'comment.created' AND payload->'data'->>'body' IS NULL
    THEN sqlc.arg(headers)::jsonb - 'response'::text ELSE sqlc.arg(headers)::jsonb END
WHERE id = sqlc.arg(id);

-- name: PurgeDeliveries :execrows
-- Una tanda: el primer repaso de mucho atraso no es una transacción de horas.
DELETE FROM webhook_deliveries WHERE id IN (SELECT d.id FROM webhook_deliveries d WHERE d.created_at < $1 LIMIT 5000);

-- name: CommentTextPublished :one
-- El comentario sigue a la vista (ni borrado ni oculto, ni en una discusión oculta) y no se editó después de `since` (cuando se guardó la entrega). Si no,
-- el texto guardado en ella no sale más.
SELECT EXISTS (SELECT 1 FROM conv_comments c WHERE c.id = sqlc.arg(id)::uuid AND c.deleted_at IS NULL
    AND (c.edited_at IS NULL OR c.edited_at <= sqlc.arg(since)::timestamptz)
    AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
    AND NOT EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)) AS published;

-- Pendientes recientes de un webhook y de toda su organización, para el tope de cola. Lo de hace más de un día ya no está en
-- la cola (los reintentos caben en unas horas).
-- name: CountPendingDeliveries :one
SELECT count(*) FILTER (WHERE d.webhook_id = sqlc.arg(webhook_id)::uuid)::int AS of_hook, count(*)::int AS of_org
FROM webhooks w JOIN webhook_deliveries d ON d.webhook_id = w.id AND d.state = 'pending' AND d.created_at > now() - interval '24 hours'
WHERE w.org_id = (SELECT h.org_id FROM webhooks h WHERE h.id = sqlc.arg(webhook_id)::uuid);

-- name: FailDelivery :exec
UPDATE webhook_deliveries SET state = 'failed', error = $2 WHERE id = $1;

-- De quién es un webhook para repartir turnos: su organización y quien la creó (o ella misma si no consta).
-- name: WebhookPayer :one
SELECT w.org_id, COALESCE(o.created_by, w.org_id)::uuid AS payer
FROM webhooks w LEFT JOIN org_origins o ON o.organization_id = w.org_id
WHERE w.id = $1;

-- name: NamesQuarantinedAccount :one
-- Si el texto nombra una cuenta apartada: por su nombre de cuenta o por el nombre visible que la cuarentena le guardó.
SELECT EXISTS (SELECT 1 FROM users u WHERE u.quarantined_at IS NOT NULL AND (sqlc.arg(payload)::text ~* ('(^|[^a-z0-9-])' || u.handle || '($|[^a-z0-9-])')
    OR EXISTS (SELECT 1 FROM quarantine_stash q WHERE q.tbl = 'users' AND q.col = 'display_name' AND q.row_id = u.id::text
        AND char_length(q.original) >= 8 AND strpos(sqlc.arg(payload)::text, q.original) > 0)))::boolean AS named;
