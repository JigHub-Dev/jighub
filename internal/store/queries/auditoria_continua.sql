-- Envío continuo de la auditoría (internal/auditstream).

-- Sin filas: otro alta tomó ese hueco a la vez.
-- name: CreateAuditStream :one
INSERT INTO audit_streams (id, org_id, slot, kind, format, name, url, bucket, region, prefix, access_key_id, secret_sealed, token_sealed, created_by)
VALUES (sqlc.arg(id), sqlc.narg(org_id), sqlc.arg(slot), sqlc.arg(kind), sqlc.arg(format), sqlc.arg(name), sqlc.arg(url), sqlc.arg(bucket), sqlc.arg(region),
        sqlc.arg(prefix), sqlc.arg(access_key_id), sqlc.arg(secret_sealed), sqlc.narg(token_sealed), sqlc.narg(created_by))
ON CONFLICT (org_id, slot) DO NOTHING
RETURNING *;

-- name: GetAuditStream :one
SELECT * FROM audit_streams WHERE id = $1;

-- Los de una organización, o los de la instalación con org_id nulo: nunca mezclados.
-- name: ListAuditStreams :many
SELECT * FROM audit_streams WHERE org_id IS NOT DISTINCT FROM sqlc.narg(org_id)::uuid ORDER BY created_at, id;

-- El identificador no cambia: un destino se edita entero y vuelve a intentar enseguida.
-- name: UpdateAuditStream :exec
UPDATE audit_streams SET format = sqlc.arg(format), name = sqlc.arg(name), url = sqlc.arg(url), bucket = sqlc.arg(bucket),
    region = sqlc.arg(region), prefix = sqlc.arg(prefix), access_key_id = sqlc.arg(access_key_id), secret_sealed = sqlc.arg(secret_sealed),
    token_sealed = sqlc.narg(token_sealed), version = version + 1, failures = 0, failing_since = NULL, next_attempt_at = NULL, updated_at = now()
WHERE id = sqlc.arg(id);

-- name: SetAuditStreamSecret :exec
UPDATE audit_streams SET previous_secret_sealed = secret_sealed, previous_secret_until = now() + interval '24 hours',
    secret_sealed = sqlc.arg(secret_sealed), version = version + 1, updated_at = now() WHERE id = sqlc.arg(id);

-- name: SetAuditStreamActive :exec
UPDATE audit_streams SET active = sqlc.arg(active), version = version + 1, updated_at = now() WHERE id = sqlc.arg(id);

-- name: PauseAuditStream :execrows
UPDATE audit_streams SET paused_at = sqlc.arg(now), paused_reason = sqlc.arg(reason), updated_at = now()
WHERE id = sqlc.arg(id) AND version = sqlc.arg(version) AND paused_at IS NULL;

-- name: ResumeAuditStream :exec
UPDATE audit_streams SET active = true, paused_at = NULL, paused_reason = '', failures = 0, failing_since = NULL, next_attempt_at = NULL,
    version = version + 1, updated_at = now()
WHERE id = $1;

-- Una prueba que llega adelanta el reintento que esperaba.
-- name: RetryAuditStreamNow :exec
UPDATE audit_streams SET next_attempt_at = NULL WHERE id = $1;

-- name: DeleteAuditStream :exec
DELETE FROM audit_streams WHERE id = $1;

-- name: DeleteAuditStreamQueue :exec
DELETE FROM audit_stream_queue WHERE stream_id = $1;

-- Lo que quedó sin destino (se borró su organización, o alguien escribía auditoría mientras se quitaba).
-- name: SweepAuditStreamQueue :execrows
DELETE FROM audit_stream_queue q WHERE NOT EXISTS (SELECT 1 FROM audit_streams s WHERE s.id = q.stream_id);

-- name: ListAllAuditStreams :many
SELECT * FROM audit_streams ORDER BY id;

-- Deja en la cola de un destino como mucho max_rows eventos, descartando los más antiguos, y lo anota en la misma
-- sentencia. El lote sin confirmar no se toca: se reintenta igual.
-- name: TrimAuditStreamQueue :execrows
WITH corte AS (
    SELECT c.event_id FROM audit_stream_queue c WHERE c.stream_id = sqlc.arg(stream_id)
    ORDER BY c.event_id DESC OFFSET sqlc.arg(max_rows) LIMIT 1
), fuera AS (
    DELETE FROM audit_stream_queue q USING corte, audit_streams s
    WHERE q.stream_id = sqlc.arg(stream_id) AND s.id = q.stream_id AND q.event_id <= corte.event_id AND q.event_id <> ALL(s.inflight)
    RETURNING q.event_at
), cuenta AS (
    SELECT count(*) AS n, min(fuera.event_at) AS desde, max(fuera.event_at) AS hasta FROM fuera
)
UPDATE audit_streams a SET dropped = a.dropped + cuenta.n, dropped_at = sqlc.arg(now),
    dropped_from = LEAST(a.dropped_from, cuenta.desde), dropped_to = GREATEST(a.dropped_to, cuenta.hasta)
FROM cuenta WHERE a.id = sqlc.arg(stream_id) AND cuenta.n > 0;

-- Los ámbitos con algo que mandar: una organización, o la instalación (org_id nulo).
-- name: DueAuditScopes :many
SELECT DISTINCT s.org_id FROM audit_streams s
WHERE s.active AND s.paused_at IS NULL AND (s.next_attempt_at IS NULL OR s.next_attempt_at <= sqlc.arg(now))
  AND EXISTS (SELECT 1 FROM audit_stream_queue q WHERE q.stream_id = s.id);

-- Los destinos de un ámbito a los que les toca, el que más lleva sin intentarse primero.
-- name: DueAuditStreamsOf :many
SELECT s.id FROM audit_streams s
WHERE s.org_id IS NOT DISTINCT FROM sqlc.narg(org_id) AND s.active AND s.paused_at IS NULL
  AND (s.next_attempt_at IS NULL OR s.next_attempt_at <= sqlc.arg(now))
  AND EXISTS (SELECT 1 FROM audit_stream_queue q WHERE q.stream_id = s.id)
ORDER BY greatest(s.last_sent_at, s.last_error_at) NULLS FIRST, s.id;

-- name: AuditStreamPending :one
SELECT count(*) AS pending, min(event_at)::timestamptz AS oldest FROM audit_stream_queue WHERE stream_id = $1;

-- name: NextAuditStreamRows :many
SELECT event_id, event_at, org_id FROM audit_stream_queue WHERE stream_id = sqlc.arg(stream_id) ORDER BY event_id LIMIT sqlc.arg(max_rows);

-- name: AuditStreamRows :many
SELECT event_id, event_at, org_id FROM audit_stream_queue
WHERE stream_id = sqlc.arg(stream_id) AND event_id = ANY(sqlc.arg(ids)::bigint[]) ORDER BY event_id;

-- Los eventos de un lote. Las fechas acotan las particiones que se miran; org_id acota lo que un destino de organización
-- puede recibir, además de la seguridad por filas.
-- name: AuditStreamEvents :many
SELECT a.id, a.at, a.org_id, a.actor_id, a.actor_kind, a.on_behalf_of, a.action, a.resource_kind, a.resource_id, a.result, a.ip, a.token_id, a.detail,
       coalesce(u.handle, '')::text AS actor_handle, coalesce(o.slug, '')::text AS org_slug
FROM audit_events a LEFT JOIN users u ON u.id = a.actor_id LEFT JOIN organizations o ON o.id = a.org_id
WHERE a.id = ANY(sqlc.arg(ids)::bigint[]) AND a.at >= sqlc.arg(from_at) AND a.at <= sqlc.arg(to_at)
  AND (sqlc.narg(org_id)::uuid IS NULL OR a.org_id = sqlc.narg(org_id)::uuid)
ORDER BY a.id;

-- name: DropAuditStreamRows :execrows
DELETE FROM audit_stream_queue WHERE stream_id = sqlc.arg(stream_id) AND event_id = ANY(sqlc.arg(ids)::bigint[]);

-- name: DropAuditStreamRowsBefore :execrows
DELETE FROM audit_stream_queue WHERE stream_id = sqlc.arg(stream_id) AND event_at < sqlc.arg(before);

-- name: CountAuditStreamSkipped :exec
UPDATE audit_streams SET skipped = skipped + sqlc.arg(n), skipped_at = sqlc.arg(now),
    skipped_before = coalesce(sqlc.narg(before)::timestamptz, skipped_before), inflight = '{}'
WHERE id = sqlc.arg(id);

-- name: SetAuditStreamInflight :exec
UPDATE audit_streams SET inflight = sqlc.arg(inflight)::bigint[] WHERE id = sqlc.arg(id);

-- El receptor confirmó: sale de la cola exactamente lo enviado y se anota, en una sola sentencia. Lo que del lote ya no
-- estaba en la cola lo había contado como descartado un recorte que no llegó a ver la reserva: se descuenta, porque llegó.
-- name: AckAuditStream :exec
WITH gone AS (
    DELETE FROM audit_stream_queue WHERE stream_id = sqlc.arg(id) AND event_id = ANY(sqlc.arg(ids)::bigint[]) RETURNING 1
), recortados AS (
    SELECT cardinality(sqlc.arg(ids)::bigint[]) - count(*) AS n FROM gone
)
UPDATE audit_streams SET inflight = '{}', last_sent_at = sqlc.arg(now), last_event_id = sqlc.arg(last_event_id)::bigint,
    last_event_at = sqlc.arg(last_event_at), sent = sent + cardinality(sqlc.arg(ids)::bigint[]), failures = 0, failing_since = NULL,
    next_attempt_at = NULL,
    dropped = greatest(dropped - recortados.n, 0),
    dropped_at = CASE WHEN dropped > recortados.n THEN dropped_at END,
    dropped_from = CASE WHEN dropped > recortados.n THEN dropped_from END,
    dropped_to = CASE WHEN dropped > recortados.n THEN dropped_to END
FROM recortados
WHERE audit_streams.id = sqlc.arg(id) AND audit_streams.inflight = sqlc.arg(ids)::bigint[];

-- name: FailAuditStream :exec
UPDATE audit_streams SET failures = failures + 1, failing_since = coalesce(failing_since, sqlc.arg(now)::timestamptz), last_error = sqlc.arg(last_error),
    last_error_at = sqlc.arg(now)::timestamptz, next_attempt_at = sqlc.arg(next_attempt_at)
WHERE id = sqlc.arg(id) AND version = sqlc.arg(version);
