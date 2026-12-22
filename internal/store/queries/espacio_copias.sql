-- Copias de proyectos borrados que jig aún guarda (internal/espacio/copias.go).

-- name: ExpectDeletedBackup :one
-- Repetir un borrado cortado usa la misma fila: el mismo `id` hace que jig conteste lo mismo. fresh: la creó esta llamada. Si jig
-- aún tiene el proyecto (jig_has_it), nada se borró todavía: lo que se borre ahora lo paga la dueña de ahora.
INSERT INTO deleted_backups (project_id, org_id, jigd_project, owner_kind, owner_id)
VALUES (sqlc.arg(project_id), sqlc.arg(org_id), sqlc.arg(jigd_project), sqlc.arg(owner_kind), sqlc.arg(owner_id))
ON CONFLICT (project_id) DO UPDATE SET
    owner_kind = CASE WHEN deleted_backups.bytes IS NULL AND sqlc.arg(jig_has_it)::boolean
        THEN EXCLUDED.owner_kind ELSE deleted_backups.owner_kind END,
    owner_id = CASE WHEN deleted_backups.bytes IS NULL AND sqlc.arg(jig_has_it)::boolean
        THEN EXCLUDED.owner_id ELSE deleted_backups.owner_id END,
    requested_at = CASE WHEN deleted_backups.bytes IS NULL AND sqlc.arg(jig_has_it)::boolean
        THEN now() ELSE deleted_backups.requested_at END
RETURNING *, (xmax = 0)::boolean AS fresh;

-- name: ConfirmDeletedBackup :exec
-- Vuelve a crear la anotación si otra petición del mismo borrado, que falló, la quitó entretanto.
INSERT INTO deleted_backups (id, project_id, org_id, jigd_project, owner_kind, owner_id, bytes, expires_ms)
VALUES (sqlc.arg(id), sqlc.arg(project_id), sqlc.arg(org_id), sqlc.arg(jigd_project), sqlc.arg(owner_kind), sqlc.arg(owner_id),
    sqlc.arg(bytes)::bigint, sqlc.arg(expires_ms)::bigint)
ON CONFLICT (project_id) DO UPDATE SET bytes = EXCLUDED.bytes, expires_ms = EXCLUDED.expires_ms;

-- name: DropDeletedBackup :exec
-- Solo lo que jig no ha confirmado.
DELETE FROM deleted_backups WHERE id = $1 AND bytes IS NULL;

-- name: ForgetDeletedBackup :exec
-- La copia confirmada que caducó o que jig ya no tiene.
DELETE FROM deleted_backups WHERE id = sqlc.arg(id) AND expires_ms = sqlc.arg(expires_ms)::bigint;

-- name: ResizeDeletedBackup :exec
UPDATE deleted_backups SET bytes = sqlc.arg(bytes)::bigint WHERE id = sqlc.arg(id) AND expires_ms = sqlc.arg(expires_ms)::bigint;

-- name: ListPaidDeletedBackups :many
-- Las que alguien sigue pagando: confirmadas y de una cuenta u organización que existe. La de una cuenta cerrada no la paga nadie.
SELECT * FROM deleted_backups d WHERE d.expires_ms IS NOT NULL AND (
    (d.owner_kind = 'persona' AND EXISTS (SELECT 1 FROM users u WHERE u.id = d.owner_id AND u.deleted_at IS NULL))
    OR (d.owner_kind = 'org' AND EXISTS (SELECT 1 FROM organizations o WHERE o.id = d.owner_id)));

-- name: ListDeletedBackups :many
SELECT * FROM deleted_backups ORDER BY requested_at, id;

-- name: SumDeletedBackups :one
-- org_ids: las organizaciones de la cuenta. Lo que una pagó por sí sola lo sigue pagando quien ahora responde de ella (volvió a
-- un plan base).
SELECT COALESCE(sum(bytes), 0)::bigint AS bytes FROM deleted_backups
WHERE expires_ms > sqlc.arg(now_ms)::bigint AND (owner_kind = sqlc.arg(owner_kind) AND owner_id = sqlc.arg(owner_id)
    OR owner_kind = 'org' AND owner_id = ANY (sqlc.arg(org_ids)::uuid[]));
