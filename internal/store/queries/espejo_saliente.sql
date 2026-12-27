-- Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md).

-- name: CreatePushMirror :one
INSERT INTO project_push_mirrors (id, org_id, project_id, url, branch, token_sealed, status, pause_reason, created_by)
VALUES (sqlc.arg(id), sqlc.arg(org_id), sqlc.arg(project_id), sqlc.arg(url), sqlc.arg(branch), sqlc.narg(token_sealed),
    sqlc.arg(status), sqlc.arg(pause_reason), sqlc.arg(created_by)) RETURNING *;

-- name: GetPushMirror :one
SELECT * FROM project_push_mirrors WHERE id = $1;

-- name: GetPushMirrorByProject :one
SELECT * FROM project_push_mirrors WHERE project_id = $1;

-- Reserva el destino para un envío: solo uno a la vez, y una reserva de hace más de una hora se da por abandonada.
-- name: ClaimPushMirror :one
UPDATE project_push_mirrors SET running_since = now()
WHERE id = $1 AND status = 'activo' AND (running_since IS NULL OR running_since < now() - interval '1 hour') RETURNING *;

-- name: ReleasePushMirror :exec
UPDATE project_push_mirrors SET running_since = NULL WHERE id = $1;

-- name: PushMirrorSent :exec
UPDATE project_push_mirrors SET last_tx = sqlc.arg(last_tx), last_head = sqlc.arg(last_head), last_sent_at = now(), failures = 0, error = '',
    running_since = NULL, next_run_at = now() + interval '1 minute', updated_at = now()
WHERE id = sqlc.arg(id);

-- El tronco no se movió: se vuelve a mirar en un minuto.
-- name: PushMirrorIdle :exec
UPDATE project_push_mirrors SET next_run_at = now() + interval '1 minute' WHERE id = $1;

-- Un fallo que puede arreglarse solo: cada vez se espera el doble, hasta una hora.
-- name: PushMirrorFailed :one
UPDATE project_push_mirrors SET error = sqlc.arg(error), failures = failures + 1, running_since = NULL, updated_at = now(),
    next_run_at = now() + make_interval(mins => LEAST(1 << LEAST(failures, 6), 60))
WHERE id = sqlc.arg(id) RETURNING *;

-- name: PausePushMirror :exec
UPDATE project_push_mirrors SET status = 'pausado', pause_reason = sqlc.arg(pause_reason), error = sqlc.arg(error), running_since = NULL,
    updated_at = now()
WHERE id = sqlc.arg(id);

-- Reintentar: quien lo pide responde desde ahora por el envío. No suelta la reserva de un envío en marcha.
-- name: RetryPushMirror :one
UPDATE project_push_mirrors SET status = 'activo', pause_reason = '', error = '', failures = 0, next_run_at = now(), updated_at = now(),
    token_sealed = COALESCE(sqlc.narg(token_sealed)::bytea, token_sealed), created_by = sqlc.arg(created_by)
WHERE id = sqlc.arg(id) RETURNING *;

-- La organización prohibió enviar fuera: sus envíos se paran. `failures = -1` en uno parado: falta avisar (lo hace el reloj).
-- name: PauseOrgPushMirrors :exec
UPDATE project_push_mirrors SET status = 'pausado', pause_reason = 'regla', failures = -1, running_since = NULL, updated_at = now(),
    error = 'Las reglas de la organización no permiten enviar el código a repositorios externos.'
WHERE org_id = $1 AND status = 'activo';

-- name: SetOrgForbidPushMirror :exec
UPDATE organizations SET forbid_push_mirror = sqlc.arg(forbid_push_mirror) WHERE id = sqlc.arg(id);

-- Los parados por fuera del envío (una regla, una cuenta borrada) de los que aún no se avisó.
-- name: ListUntoldPushMirrors :many
SELECT * FROM project_push_mirrors WHERE status = 'pausado' AND failures < 0 ORDER BY updated_at LIMIT 100;

-- name: PushMirrorTold :execrows
UPDATE project_push_mirrors SET failures = 0 WHERE id = $1 AND status = 'pausado' AND failures < 0;

-- name: DeletePushMirror :exec
DELETE FROM project_push_mirrors WHERE id = $1;

-- Destinos activos a los que toca mirar si el tronco se movió.
-- name: ListDuePushMirrors :many
SELECT * FROM project_push_mirrors
WHERE status = 'activo' AND next_run_at <= now() AND (running_since IS NULL OR running_since < now() - interval '1 hour')
ORDER BY next_run_at LIMIT 500;

-- Versiones publicadas desde `since` cuya etiqueta toca mirar: las de principal que ya llegaron al destino y las de otros
-- troncos (no se envían, pero se dice), sin atender todavía o en `again`. Los borradores y las retiradas no salen nunca.
-- name: ListPushTagReleases :many
SELECT tag, trunk, tx FROM releases
WHERE project_id = sqlc.arg(project_id) AND state = 'published' AND withdrawn_at IS NULL
  AND published_at >= sqlc.arg(since)::timestamptz
  AND (trunk <> 'principal' OR tx <= sqlc.arg(sent_tx)::bigint)
  AND (NOT (tag = ANY(sqlc.arg(seen)::text[])) OR tag = ANY(sqlc.arg(again)::text[]))
ORDER BY (tag = ANY(sqlc.arg(seen)::text[])), tx, tag
LIMIT 100;

-- Las publicadas antes de `since`, que no se etiquetan solas.
-- name: CountEarlierPushTags :one
SELECT count(*)::int FROM releases
WHERE project_id = sqlc.arg(project_id) AND state = 'published' AND withdrawn_at IS NULL AND trunk = 'principal'
  AND published_at < sqlc.arg(since)::timestamptz;

-- Alguien pidió etiquetar también las anteriores.
-- name: PushMirrorTagEarlier :exec
UPDATE project_push_mirrors SET tags_since = to_timestamp(0), updated_at = now() WHERE id = $1;

-- name: PushMirrorTags :exec
UPDATE project_push_mirrors SET tags_seen = sqlc.arg(tags_seen)::text[], tags_skipped = sqlc.arg(tags_skipped)::jsonb
WHERE id = sqlc.arg(id);

-- El código llegó pero las etiquetas no: se anota lo enviado sin poner a cero la cuenta de fallos.
-- name: PushMirrorAdvanced :exec
UPDATE project_push_mirrors SET last_tx = sqlc.arg(last_tx), last_head = sqlc.arg(last_head), last_sent_at = now()
WHERE id = sqlc.arg(id);
