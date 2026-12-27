-- name: CreateRequestUndo :one
-- Nace ya cogido: si el proyecto tiene otro en marcha, no se crea.
INSERT INTO request_undos (id, project_id, source_kind, source, motive, allow_mass_delete, accepted_later, created_by, holder, lease_until)
VALUES (sqlc.arg(id), sqlc.arg(project_id), sqlc.arg(source_kind), sqlc.arg(source), sqlc.arg(motive), sqlc.arg(allow_mass_delete),
    sqlc.arg(accepted_later), sqlc.narg(created_by), sqlc.arg(holder)::uuid, now() + make_interval(secs => sqlc.arg(seconds)::int))
RETURNING *;

-- name: GetRequestUndo :one
SELECT * FROM request_undos WHERE project_id = $1 AND id = $2;

-- name: OpenRequestUndo :one
SELECT * FROM request_undos WHERE project_id = $1 AND source_kind = $2 AND source = $3 AND state = 'open';

-- name: ListRequestUndos :many
SELECT * FROM request_undos WHERE project_id = $1 ORDER BY created_at DESC, id LIMIT 50;

-- name: ConfirmRequestUndo :exec
UPDATE request_undos SET motive = $3, allow_mass_delete = $4, accepted_later = $5, updated_at = now() WHERE project_id = $1 AND id = $2;

-- name: ReleaseExpiredRequestUndos :exec
UPDATE request_undos SET holder = NULL, lease_until = NULL WHERE project_id = $1 AND lease_until < now();

-- name: TakeRequestUndo :execrows
UPDATE request_undos SET holder = sqlc.arg(holder)::uuid, lease_until = now() + make_interval(secs => sqlc.arg(seconds)::int),
    stopped_tx = 0, stopped_why = '', updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND holder IS NULL AND state = 'open';

-- name: RenewRequestUndo :execrows
UPDATE request_undos SET lease_until = now() + make_interval(secs => sqlc.arg(seconds)::int)
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND holder = sqlc.arg(holder)::uuid;

-- name: FinishRequestUndo :exec
UPDATE request_undos SET state = sqlc.arg(state), stopped_tx = sqlc.arg(stopped_tx), stopped_why = sqlc.arg(stopped_why),
    holder = NULL, lease_until = NULL, updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND holder = sqlc.arg(holder)::uuid;

-- name: CloseRequestUndoAsRedone :execrows
UPDATE request_undos SET state = 'redone', updated_at = now() WHERE project_id = $1 AND id = $2 AND holder IS NULL;

-- name: PutRequestUndoStep :exec
INSERT INTO request_undo_steps (undo_id, project_id, tx, why, state) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (undo_id, tx) DO UPDATE SET state = CASE
    WHEN excluded.state = 'omitted' THEN 'omitted'
    WHEN request_undo_steps.state = 'omitted' THEN excluded.state
    ELSE request_undo_steps.state END;

-- name: SetRequestUndoStep :exec
UPDATE request_undo_steps SET state = $4, new_tx = $5, approval = $6 WHERE project_id = $1 AND undo_id = $2 AND tx = $3;

-- name: ListRequestUndoSteps :many
SELECT * FROM request_undo_steps WHERE project_id = $1 AND undo_id = $2 ORDER BY tx DESC;

-- name: UndoChangesByTask :many
SELECT tx FROM trunk_index WHERE project_id = $1 AND task = $2 AND kind = 'land' ORDER BY tx LIMIT $3;
