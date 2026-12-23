-- Crear, archivar y borrar proyectos (docs/PROYECTOS.md).

-- Los nombres de jig que no se registran al sincronizar (con rls.Maintenance): lo apuntado como escrito y lo que dejó una
-- importación de antes que no terminó bien, que pudo quedar escrito en jig sin llegar a apuntarse y ser de un repositorio
-- privado. project_imports ya no la escribe nadie; aquí se sigue leyendo para que eso no se publique en otra organización.
-- name: ListImportingJigdNames :many
SELECT jigd_project FROM project_imports WHERE state <> 'done' AND project_id IS NULL
UNION SELECT jigd_project FROM project_import_writes;

-- Un proyecto de jighub que ya existía (lo registró la sincronización de jigd) se completa; uno que alguien creó a mano, no.
-- name: AdoptOrCreateProject :one
INSERT INTO projects (org_id, slug, name, description, jigd_project, visibility, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (org_id, jigd_project) DO UPDATE
    SET name = EXCLUDED.name, description = EXCLUDED.description, visibility = EXCLUDED.visibility, created_by = EXCLUDED.created_by
    WHERE projects.created_by IS NULL
RETURNING *;

-- name: ProjectNameTaken :one
SELECT (EXISTS (SELECT 1 FROM projects p WHERE p.jigd_project = $1)
    OR EXISTS (SELECT 1 FROM project_reservations r WHERE r.jigd_project = $1 AND r.expires_at > now()))::boolean AS taken;

-- name: SlugTaken :one
SELECT (EXISTS (SELECT 1 FROM projects p WHERE p.org_id = sqlc.arg(org_id) AND jighub_clave(p.slug) = jighub_clave(sqlc.arg(slug)::text))
    OR EXISTS (SELECT 1 FROM project_reservations r WHERE r.org_id = sqlc.arg(org_id) AND jighub_clave(r.slug) = jighub_clave(sqlc.arg(slug)::text) AND r.expires_at > now()))::boolean AS taken;

-- name: ArchiveProject :one
UPDATE projects SET archived_at = now(), archived_by = $2 WHERE id = $1 AND archived_at IS NULL RETURNING *;

-- name: UnarchiveProject :one
UPDATE projects SET archived_at = NULL, archived_by = NULL WHERE id = $1 AND archived_at IS NOT NULL RETURNING *;

-- Las filas de `ids` son las que registraron el proyecto de jig que se borra (no las que están en duda).
-- name: DeleteProjectsByJigdName :many
DELETE FROM projects WHERE org_id = $1 AND jigd_project = $2 AND id = ANY(sqlc.arg(ids)::uuid[]) RETURNING id, slug;

-- Una llave vaciada al arrancar (onboarding/retirar_importacion.go) vale como que no hay.
-- name: GetDeployKey :one
SELECT * FROM project_deploy_keys WHERE project_id = $1 AND octet_length(key_sealed) > 0;

-- Una llave por proyecto: si ya tenía, se queda la que está, salvo que esté vaciada.
-- name: CreateDeployKey :exec
INSERT INTO project_deploy_keys (project_id, org_id, public_key, key_sealed) VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id) DO UPDATE SET public_key = EXCLUDED.public_key, key_sealed = EXCLUDED.key_sealed, created_at = now()
WHERE octet_length(project_deploy_keys.key_sealed) = 0;

-- name: ReplaceDeployKey :exec
INSERT INTO project_deploy_keys (project_id, org_id, public_key, key_sealed) VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id) DO UPDATE SET public_key = EXCLUDED.public_key, key_sealed = EXCLUDED.key_sealed, created_at = now();

-- Cuántos hay de cada cosa que se perdería al borrar el proyecto (para decírselo a quien confirma).
-- name: CountProjectStuff :one
SELECT
    (SELECT count(*) FROM trunk_index t WHERE t.project_id = $1)::int AS lands,
    (SELECT count(*) FROM project_roles_live r WHERE r.project_id = $1)::int AS roles;

-- Lo que un alta pidió escribir en jig (project_import_writes).
-- name: GetImportWrite :one
SELECT * FROM project_import_writes WHERE import_id = $1;

-- Antes de pedírselo a jig. Repetirlo no cambia lo apuntado.
-- name: NoteImportWrite :one
INSERT INTO project_import_writes (import_id, org_id, jigd_project) VALUES ($1, $2, $3)
ON CONFLICT (import_id) DO UPDATE SET jigd_project = EXCLUDED.jigd_project RETURNING *;

-- name: SetImportWriteMade :exec
UPDATE project_import_writes SET made_id = $2, made_ms = $3, made_tip = $4 WHERE import_id = $1;

-- name: DropImportWrite :exec
DELETE FROM project_import_writes WHERE import_id = $1;

-- name: ClaimImportWrite :one
UPDATE project_import_writes SET undo_until = now() + interval '30 minutes'
WHERE import_id = $1 AND (undo_until IS NULL OR undo_until <= now()) RETURNING *;

-- name: ReleaseImportWrite :exec
UPDATE project_import_writes SET undo_until = now(), kept = $2 WHERE import_id = $1;

-- Lo apuntado que nadie tiene apartado, lo que hace más que no se mira primero (con rls.Maintenance).
-- name: ListDeadImportWrites :many
SELECT w.import_id FROM project_import_writes w
WHERE w.undo_until IS NULL OR w.undo_until <= now()
ORDER BY w.undo_until NULLS FIRST, w.requested_at LIMIT 20;
