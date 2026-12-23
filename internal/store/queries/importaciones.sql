-- Crear, importar, archivar y borrar proyectos (docs/PROYECTOS.md).

-- name: CreateImport :one
INSERT INTO project_imports (id, org_id, requested_by, source_url, branch, history, slug, name, description, visibility, jigd_project, token_sealed, token_expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING *;

-- Los nombres de jig que una importación tiene tomados: en curso, o sin terminar bien. Una fallida o cancelada pudo dejar el
-- proyecto escrito en jig sin llegar a apuntarlo (respuesta perdida), así que tampoco cuenta `jigd_done_at` (con rls.Maintenance).
-- Lo que sigue apuntado como escrito cuenta aunque su importación ya no exista.
-- name: ListImportingJigdNames :many
SELECT jigd_project FROM project_imports WHERE state <> 'done' AND project_id IS NULL
UNION SELECT jigd_project FROM project_import_writes;

-- name: GetImport :one
SELECT * FROM project_imports WHERE id = $1;

-- name: ListImportsRequestedBy :many
SELECT * FROM project_imports WHERE requested_by = $1 ORDER BY created_at DESC LIMIT $2;

-- Marca el paso en que va una importación y reinicia el contador de intentos si es nuevo.
-- name: SetImportState :one
UPDATE project_imports SET state = $2, detail = $3, progress = $4, attempts = attempts + $5, updated_at = now()
WHERE id = $1 AND state NOT IN ('done', 'failed', 'canceled') RETURNING *;

-- name: SetImportProgress :exec
UPDATE project_imports SET detail = $2, progress = $3, updated_at = now()
WHERE id = $1 AND state NOT IN ('done', 'failed', 'canceled');

-- name: SetImportCommits :exec
UPDATE project_imports SET commits_total = COALESCE(sqlc.narg(commits_total), commits_total), commits_imported = COALESCE(sqlc.narg(commits_imported), commits_imported),
    default_branch = CASE WHEN sqlc.arg(default_branch)::text = '' THEN default_branch ELSE sqlc.arg(default_branch)::text END,
    detected_lang = CASE WHEN sqlc.arg(detected_lang)::text = '' THEN detected_lang ELSE sqlc.arg(detected_lang)::text END, updated_at = now()
WHERE id = sqlc.arg(id);

-- El token ya no hace falta cuando el clon está listo.
-- name: ClearImportToken :exec
UPDATE project_imports SET token_sealed = NULL, token_expires_at = NULL WHERE id = $1;

-- name: SetImportJigdDone :exec
UPDATE project_imports SET jigd_done_at = now(), updated_at = now() WHERE id = $1;

-- Línea de bitácora visible para quien mira la importación; se conservan las últimas 200.
-- name: AppendImportLog :exec
UPDATE project_imports SET updated_at = now(),
    log = CASE WHEN jsonb_array_length(log) >= 200 THEN (log - 0) || sqlc.arg(line)::jsonb ELSE log || sqlc.arg(line)::jsonb END
WHERE id = sqlc.arg(id);

-- Termina una importación (done, failed o canceled) y suelta el token cifrado. La llave ssh sobrevive solo a un fallo, para reanudar.
-- name: FinishImport :one
UPDATE project_imports SET state = sqlc.arg(state)::text, detail = sqlc.arg(detail), error_code = sqlc.arg(error_code), error = sqlc.arg(error), project_id = COALESCE(sqlc.narg(project_id), project_id),
    progress = CASE WHEN sqlc.arg(state)::text = 'done' THEN 100 ELSE progress END,
    token_sealed = NULL, token_expires_at = NULL, ssh_key_sealed = CASE WHEN sqlc.arg(state)::text = 'failed' THEN ssh_key_sealed END,
    finished_at = now(), updated_at = now()
WHERE id = sqlc.arg(id) AND state NOT IN ('done', 'failed', 'canceled') RETURNING *;

-- name: RequestImportCancel :one
UPDATE project_imports SET cancel_requested = true, updated_at = now()
WHERE id = $1 AND state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering') RETURNING *;

-- Reanudar una importación que falló: vuelve a la cola con el mismo nombre y, si hay un token nuevo, lo guarda.
-- name: ResumeImport :one
UPDATE project_imports SET state = 'queued', detail = 'En cola', error_code = '', error = '', cancel_requested = false,
    token_sealed = COALESCE(sqlc.narg(token_sealed)::bytea, token_sealed),
    token_expires_at = CASE WHEN sqlc.narg(token_sealed)::bytea IS NULL THEN token_expires_at ELSE sqlc.narg(token_expires_at)::timestamptz END,
    finished_at = NULL, updated_at = now()
WHERE id = sqlc.arg(id) AND state = 'failed' RETURNING *;

-- Quita los tokens vencidos o de importaciones ya terminadas. Devuelve cuántos.
-- name: PurgeImportTokens :execrows
UPDATE project_imports SET token_sealed = NULL, token_expires_at = NULL
WHERE token_sealed IS NOT NULL AND (token_expires_at < now() OR state IN ('done', 'failed', 'canceled'));

-- Importaciones que siguen vivas (para saber qué carpetas de trabajo no se deben tocar).
-- name: ListLiveImportIDs :many
SELECT id FROM project_imports WHERE state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering') OR (state = 'failed' AND finished_at > now() - interval '1 day');

-- name: ReplaceImportAuthors :exec
DELETE FROM project_import_authors WHERE import_id = $1;

-- name: AddImportAuthor :exec
INSERT INTO project_import_authors (import_id, email, name, commits, first_at, last_at) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (import_id, email) DO UPDATE SET name = EXCLUDED.name, commits = EXCLUDED.commits, first_at = EXCLUDED.first_at, last_at = EXCLUDED.last_at;

-- Autores de una importación con la cuenta que los reclama por un correo verificado (si la hay).
-- name: ListImportAuthors :many
SELECT a.email, a.name, a.commits, a.first_at, a.last_at,
       u.id AS user_id, u.handle AS user_handle, u.display_name AS user_display_name
FROM project_import_authors a
LEFT JOIN LATERAL (
    SELECT i.user_id FROM identities i WHERE lower(i.email) = a.email AND i.email_verified ORDER BY i.created_at LIMIT 1
) m ON true
LEFT JOIN users u ON u.id = m.user_id
WHERE a.import_id = $1 ORDER BY a.commits DESC, a.email;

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
    OR EXISTS (SELECT 1 FROM project_imports i WHERE i.jigd_project = $1 AND i.state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering'))
    OR EXISTS (SELECT 1 FROM project_reservations r WHERE r.jigd_project = $1 AND r.expires_at > now()))::boolean AS taken;

-- name: SlugTaken :one
SELECT (EXISTS (SELECT 1 FROM projects p WHERE p.org_id = sqlc.arg(org_id) AND jighub_clave(p.slug) = jighub_clave(sqlc.arg(slug)::text))
    OR EXISTS (SELECT 1 FROM project_imports i WHERE i.org_id = sqlc.arg(org_id) AND jighub_clave(i.slug) = jighub_clave(sqlc.arg(slug)::text) AND i.state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering'))
    OR EXISTS (SELECT 1 FROM project_reservations r WHERE r.org_id = sqlc.arg(org_id) AND jighub_clave(r.slug) = jighub_clave(sqlc.arg(slug)::text) AND r.expires_at > now()))::boolean AS taken;

-- name: ArchiveProject :one
UPDATE projects SET archived_at = now(), archived_by = $2 WHERE id = $1 AND archived_at IS NULL RETURNING *;

-- name: UnarchiveProject :one
UPDATE projects SET archived_at = NULL, archived_by = NULL WHERE id = $1 AND archived_at IS NOT NULL RETURNING *;

-- Las filas de `ids` son las que registraron el proyecto de jig que se borra (no las que están en duda).
-- name: DeleteProjectsByJigdName :many
DELETE FROM projects WHERE org_id = $1 AND jigd_project = $2 AND id = ANY(sqlc.arg(ids)::uuid[]) RETURNING id, slug;

-- Por ssh: la importación queda esperando a que se pegue la clave pública en el servidor de git.
-- name: AwaitImportKey :one
UPDATE project_imports SET state = 'awaiting_key', detail = 'Falta añadir la clave pública', ssh_public_key = $2, ssh_key_sealed = $3, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: LaunchImport :one
UPDATE project_imports SET state = 'queued', detail = 'En cola', updated_at = now() WHERE id = $1 AND state = 'awaiting_key' RETURNING *;

-- Descartar una importación por ssh que falló: se cierra y se borra su llave.
-- name: DiscardImport :one
UPDATE project_imports SET state = 'canceled', detail = 'Descartada', ssh_key_sealed = NULL, updated_at = now()
WHERE id = $1 AND state = 'failed' AND ssh_key_sealed IS NOT NULL RETURNING *;

-- name: ListImportsAwaitingKeySince :many
SELECT * FROM project_imports WHERE state = 'awaiting_key' AND updated_at < $1 ORDER BY updated_at LIMIT 100;

-- Borra las llaves de importaciones que ya no las van a usar.
-- name: PurgeImportKeys :execrows
UPDATE project_imports SET ssh_key_sealed = NULL
WHERE ssh_key_sealed IS NOT NULL AND (state IN ('done', 'canceled') OR (state = 'failed' AND finished_at < now() - interval '1 day'));

-- name: GetDeployKey :one
SELECT * FROM project_deploy_keys WHERE project_id = $1;

-- Una llave por proyecto: si ya tenía, se queda la que está.
-- name: CreateDeployKey :exec
INSERT INTO project_deploy_keys (project_id, org_id, public_key, key_sealed) VALUES ($1, $2, $3, $4) ON CONFLICT (project_id) DO NOTHING;

-- name: ReplaceDeployKey :exec
INSERT INTO project_deploy_keys (project_id, org_id, public_key, key_sealed) VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id) DO UPDATE SET public_key = EXCLUDED.public_key, key_sealed = EXCLUDED.key_sealed, created_at = now();

-- Cuántos hay de cada cosa que se perdería al borrar el proyecto (para decírselo a quien confirma).
-- name: CountProjectStuff :one
SELECT
    (SELECT count(*) FROM trunk_index t WHERE t.project_id = $1)::int AS lands,
    (SELECT count(*) FROM project_roles_live r WHERE r.project_id = $1)::int AS roles;

-- La importación más reciente que dio origen a un proyecto (para «Primeros pasos» y los autores).
-- name: LatestImportOfProject :one
SELECT * FROM project_imports WHERE project_id = $1 AND state = 'done' ORDER BY created_at DESC LIMIT 1;

-- Lo que una importación pidió escribir en jig (project_import_writes).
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

-- name: ImportWriteUndoing :one
SELECT EXISTS (SELECT 1 FROM project_import_writes WHERE import_id = $1 AND undo_until > now())::boolean AS undoing;

-- Quien va a deshacer bloquea primero la fila de la importación: así «Reanudar» no la devuelve a la cola entre que se mira su
-- estado y se aparta lo escrito.
-- name: LockImportState :one
SELECT state FROM project_imports WHERE id = $1 FOR UPDATE;

-- name: ClaimImportWrite :one
UPDATE project_import_writes SET undo_until = now() + interval '30 minutes'
WHERE import_id = $1 AND (undo_until IS NULL OR undo_until <= now()) RETURNING *;

-- name: ReleaseImportWrite :exec
UPDATE project_import_writes SET undo_until = now(), kept = $2 WHERE import_id = $1;

-- Lo apuntado cuya importación ya no va a seguir, lo que hace más que no se mira primero (con rls.Maintenance).
-- name: ListDeadImportWrites :many
SELECT w.import_id FROM project_import_writes w
WHERE NOT EXISTS (SELECT 1 FROM project_imports i WHERE i.id = w.import_id AND i.state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering', 'done'))
  AND (w.undo_until IS NULL OR w.undo_until <= now())
ORDER BY w.undo_until NULLS FIRST, w.requested_at LIMIT 20;

-- En jig ya no está lo que escribió: si se reanuda, lo vuelve a importar.
-- name: ForgetImportJigdDone :exec
UPDATE project_imports SET jigd_done_at = NULL, updated_at = now() WHERE id = $1 AND state <> 'done';
