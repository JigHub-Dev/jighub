-- Importar el archivo de issues de otra instalación (internal/issueload).

-- name: InsertFileImport :one
INSERT INTO issue_file_imports (project_id, requested_by, bytes, expires_at) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetFileImport :one
SELECT * FROM issue_file_imports WHERE id = $1;

-- name: OrgOfFileImport :one
SELECT p.org_id FROM issue_file_imports f JOIN projects p ON p.id = f.project_id WHERE f.id = $1;

-- name: ListFileImports :many
SELECT * FROM issue_file_imports WHERE project_id = $1 ORDER BY created_at DESC LIMIT 10;

-- name: SetFileImportChecked :execrows
UPDATE issue_file_imports SET state = 'checked', source = sqlc.arg(source), exported_by = sqlc.arg(exported_by), exported_at = sqlc.arg(exported_at),
  issues = sqlc.arg(issues), comments = sqlc.arg(comments), neutralised = sqlc.arg(neutralised),
  untyped = sqlc.arg(untyped), unknown_types = sqlc.arg(unknown_types), images = sqlc.arg(images), images_lost = sqlc.arg(images_lost)
WHERE id = sqlc.arg(id) AND state = 'uploaded';

-- name: ConfirmFileImport :execrows
UPDATE issue_file_imports SET state = 'confirmed' WHERE id = $1 AND requested_by = $2 AND state = 'checked' AND expires_at > now();

-- Va dentro de la transacción que importa: si la fila ya no está confirmada, no entra nada.
-- name: FinishFileImport :execrows
UPDATE issue_file_imports SET state = 'done', finished_at = now(), issues = sqlc.arg(issues), comments = sqlc.arg(comments), neutralised = sqlc.arg(neutralised),
  untyped = sqlc.arg(untyped), unknown_types = sqlc.arg(unknown_types), images = sqlc.arg(images), images_lost = sqlc.arg(images_lost)
WHERE id = sqlc.arg(id) AND state = 'confirmed';

-- name: FailFileImport :execrows
UPDATE issue_file_imports SET state = 'failed', error = $2, finished_at = now() WHERE id = $1 AND state IN ('uploaded', 'checked', 'confirmed');

-- name: DiscardFileImport :execrows
UPDATE issue_file_imports SET state = 'expired' WHERE id = $1 AND project_id = $2 AND state IN ('uploaded', 'checked');

-- La toma quien mete el archivo, antes de escribir nada.
-- name: LockConfirmedFileImport :one
SELECT id FROM issue_file_imports WHERE id = $1 AND state = 'confirmed' FOR UPDATE;

-- La que se está metiendo está tomada y se salta.
-- name: ExpireOverdueFileImports :execrows
UPDATE issue_file_imports SET state = 'expired' WHERE id IN (
    SELECT f.id FROM issue_file_imports f WHERE f.state IN ('uploaded', 'checked', 'confirmed') AND f.expires_at <= now()
    FOR UPDATE SKIP LOCKED);

-- name: ForgetOldFileImports :execrows
DELETE FROM issue_file_imports WHERE state IN ('failed', 'expired') AND created_at < now() - interval '30 days';

-- name: ListLiveFileImports :many
SELECT id FROM issue_file_imports WHERE state IN ('uploaded', 'checked', 'confirmed') AND expires_at > now();

-- ¿Tiene ya issues o propuestas, o se repartió algún número?
-- name: ProjectHasNumbered :one
SELECT (EXISTS (SELECT 1 FROM issues i WHERE i.project_id = sqlc.arg(project_id))
     OR EXISTS (SELECT 1 FROM proposals pr WHERE pr.project_id = sqlc.arg(project_id))
     OR EXISTS (SELECT 1 FROM project_numbers n WHERE n.project_id = sqlc.arg(project_id) AND n.last_number > 0))::boolean AS has;

-- Se queda con la numeración de un proyecto que no ha repartido ninguna: sin filas si ya repartió. La fila queda cerrada hasta
-- el final de la transacción, así que quien abra un issue a la vez espera y sigue después del último importado.
-- name: ClaimEmptyNumbering :one
INSERT INTO project_numbers (project_id, last_number) VALUES ($1, $2)
ON CONFLICT (project_id) DO UPDATE SET last_number = EXCLUDED.last_number WHERE project_numbers.last_number = 0
RETURNING last_number;

-- name: InsertLoadedMilestone :one
INSERT INTO milestones (project_id, title, description, due_on, state, created_by, created_at, closed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id;

-- El autor no es una cuenta: author_kind 'system' y sin author_id. imported_at deja fuera los `fixes` de cambios anteriores.
-- name: InsertLoadedIssue :one
INSERT INTO issues (project_id, number, title, kind, state, close_reason, duplicate_of, status, accepted, author_kind, author_name,
                    milestone_id, locked, lock_reason, pinned_at, created_at, updated_at, closed_at, closed_by, closed_by_tx, imported_at, type_id, estimate, due_on, due_quiet)
VALUES (sqlc.arg(project_id), sqlc.arg(number), sqlc.arg(title), sqlc.arg(kind), sqlc.arg(state), sqlc.narg(close_reason), sqlc.narg(duplicate_of),
        sqlc.arg(status), sqlc.arg(accepted), 'system', sqlc.arg(author_name), sqlc.narg(milestone_id), sqlc.arg(locked), sqlc.arg(lock_reason),
        sqlc.narg(pinned_at), sqlc.arg(created_at), sqlc.arg(updated_at), sqlc.narg(closed_at), sqlc.narg(closed_by), sqlc.narg(closed_by_tx), now(), sqlc.narg(type_id), sqlc.narg(estimate),
        sqlc.narg(due_on), sqlc.narg(due_quiet))
RETURNING id;

-- name: InsertLoadedComment :exec
INSERT INTO conv_comments (id, project_id, subject_kind, subject_key, role, thread_id, author_kind, author_name, body, created_at, edited_at, resolved_at, resolved_by)
VALUES (sqlc.arg(id), sqlc.arg(project_id), 'issue', sqlc.arg(subject_key), sqlc.arg(role), sqlc.narg(thread_id), 'system', sqlc.arg(author_name),
        sqlc.arg(body), sqlc.arg(created_at), sqlc.narg(edited_at), sqlc.narg(resolved_at), sqlc.narg(resolved_by));

-- Un cambio del tronco atado a un issue importado es solo una mención: nada lo lee para cerrar ni reabrir.
-- name: InsertLoadedLink :exec
INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, state)
VALUES (sqlc.arg(project_id), sqlc.arg(project_id), sqlc.arg(issue_number), sqlc.arg(tx), 'refs', 'skipped') ON CONFLICT DO NOTHING;

-- ---- quién es quién ----

-- Los nombres del origen que aparecen en los issues de un proyecto, con cuánto escribió cada uno.
-- name: ListImportedNames :many
SELECT x.name::text AS name, sum(x.n)::bigint AS total FROM (
    SELECT i.author_name AS name, count(*) AS n FROM issues i
    WHERE i.project_id = sqlc.arg(project_id) AND i.imported_at IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM issue_transfers t WHERE t.to_project_id = i.project_id AND t.to_number = i.number)
    GROUP BY i.author_name
    UNION ALL
    SELECT c.author_name, count(*) FROM conv_comments c
    WHERE c.project_id = sqlc.arg(project_id) AND c.subject_kind = 'issue' AND c.role = 'comment' AND c.author_kind = 'system'
      AND c.author_name LIKE 'importado:%' AND c.deleted_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM issue_transfers t WHERE t.to_project_id = c.project_id AND t.to_number::text = c.subject_key)
    GROUP BY c.author_name
) x WHERE x.name LIKE 'importado:%' AND x.name <> 'importado:desconocido' GROUP BY x.name ORDER BY x.name LIMIT 500;

-- name: ListImportPeople :many
SELECT pe.name, pe.user_id, u.handle, pe.confirmed_at FROM issue_import_people pe JOIN users u ON u.id = pe.user_id
WHERE pe.project_id = $1 AND u.deleted_at IS NULL ORDER BY pe.name, u.handle;

-- name: ProposeImportPerson :exec
INSERT INTO issue_import_people (project_id, name, user_id, proposed_by) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING;

-- Solo la cuenta propuesta: user_id es el de la sesión.
-- name: ConfirmImportPerson :execrows
UPDATE issue_import_people SET confirmed_at = now() WHERE project_id = $1 AND name = $2 AND user_id = $3 AND confirmed_at IS NULL;

-- name: DeleteImportPerson :execrows
DELETE FROM issue_import_people WHERE project_id = $1 AND name = $2 AND user_id = $3;
