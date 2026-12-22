-- Espejo entrante (docs/ESPEJO-ENTRANTE.md).

-- name: CreateMirror :one
INSERT INTO project_mirrors (id, org_id, project_id, url, branch, token_sealed, interval_secs, created_by, hook_sealed)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING *;

-- name: GetMirror :one
SELECT * FROM project_mirrors WHERE id = $1;

-- name: GetMirrorByProject :one
SELECT * FROM project_mirrors WHERE project_id = $1;

-- Un espejo pausado en la portada del proyecto.
-- name: GetPausedMirrorByProject :one
SELECT * FROM project_mirrors WHERE project_id = $1 AND status = 'pausado';

-- Reserva el espejo para una corrida: solo una a la vez, y una reserva de hace más de dos horas se da por abandonada.
-- name: ClaimMirror :one
UPDATE project_mirrors SET running_since = now()
WHERE id = $1 AND (running_since IS NULL OR running_since < now() - interval '2 hours') RETURNING *;

-- name: ReleaseMirror :exec
UPDATE project_mirrors SET running_since = NULL WHERE id = $1;

-- Termina bien una corrida: guarda hasta dónde llegó y cuándo toca la próxima (ya, si llegó un aviso mientras corría).
-- name: MirrorSynced :one
UPDATE project_mirrors SET last_upstream_sha = sqlc.arg(last_upstream_sha), last_head = sqlc.arg(last_head), last_tx = sqlc.arg(last_tx),
    last_synced_at = now(), last_count = sqlc.arg(last_count), error = '', running_since = NULL, updated_at = now(),
    next_run_at = CASE WHEN hook_at >= running_since THEN now() + interval '1 minute' ELSE now() + make_interval(secs => interval_secs) END
WHERE id = sqlc.arg(id) RETURNING *;

-- Una corrida falló sin remedio inmediato: el espejo sigue activo y se vuelve a intentar al llegar el intervalo.
-- name: MirrorFailed :one
UPDATE project_mirrors SET error = $2, running_since = NULL, updated_at = now(), next_run_at = now() + make_interval(secs => interval_secs)
WHERE id = $1 RETURNING *;

-- Pausa el espejo con el motivo; no se intenta de nuevo hasta que una persona lo reanude.
-- name: PauseMirror :one
UPDATE project_mirrors SET status = 'pausado', pause_reason = $2, error = $3, running_since = NULL, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: ResumeMirror :one
-- Al reanudar se olvida hasta dónde llegó jig (`last_tx`): quien reanuda decide seguir y el punto común se vuelve a buscar.
UPDATE project_mirrors SET status = 'activo', pause_reason = '', error = '', last_tx = 0, running_since = NULL, next_run_at = now(), updated_at = now(),
    token_sealed = COALESCE(sqlc.narg(token_sealed)::bytea, token_sealed), created_by = sqlc.arg(created_by)
WHERE id = sqlc.arg(id) AND status = 'pausado' RETURNING *;

-- name: SetMirrorHook :exec
UPDATE project_mirrors SET hook_sealed = $2, updated_at = now() WHERE id = $1;

-- Anota un aviso del webhook; un espejo pausado no devuelve fila y no se encola.
-- name: MirrorHooked :one
-- Si el aviso no encola enseguida (llegan muy seguidos), el reloj lo recoge en un minuto.
UPDATE project_mirrors SET hook_at = now(), next_run_at = LEAST(next_run_at, now() + interval '1 minute')
WHERE id = $1 AND status = 'activo' RETURNING id;

-- name: DeleteMirror :exec
DELETE FROM project_mirrors WHERE id = $1;

-- Espejos activos a los que les toca sincronizar.
-- name: ListDueMirrors :many
SELECT id FROM project_mirrors
WHERE status = 'activo' AND next_run_at <= now() AND (running_since IS NULL OR running_since < now() - interval '2 hours')
ORDER BY next_run_at LIMIT 100;

-- Ids de todos los espejos (para saber qué carpetas de trabajo se conservan).
-- name: ListMirrorIDs :many
SELECT id FROM project_mirrors;

-- name: InsertMirrorRun :exec
INSERT INTO project_mirror_runs (mirror_id, trigger, result, commits, from_sha, to_sha, message, started_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: PruneMirrorRuns :exec
DELETE FROM project_mirror_runs r WHERE r.mirror_id = $1 AND r.id NOT IN (SELECT k.id FROM project_mirror_runs k WHERE k.mirror_id = $1 ORDER BY k.id DESC LIMIT 50);

-- name: ListMirrorRuns :many
SELECT * FROM project_mirror_runs WHERE mirror_id = $1 ORDER BY id DESC LIMIT $2;

-- name: SetMirrorCloneBytes :exec
-- Lo que ocupa el clon en el disco de jighub: cuenta en el tope del dueño (espacio.sql).
UPDATE project_mirrors SET clone_bytes = $2 WHERE id = $1;
