-- La lista de lo eliminado para siempre (internal/purgados) y lo que hace falta para volver a aplicarla sobre una base
-- restaurada.

-- name: InsertPurgedLine :exec
INSERT INTO purged_log (line) VALUES (sqlc.arg(line)) ON CONFLICT DO NOTHING;

-- name: ListPurgedLines :many
SELECT line FROM purged_log ORDER BY line;

-- key es «proyecto:número».
-- name: HasPurgedProposalTitle :one
SELECT EXISTS (SELECT 1 FROM purged_log WHERE line LIKE '% titulo-propuesta ' || sqlc.arg(key)::text || ':%');

-- Antes de vaciar el contenido de una versión en una base anterior, en la que su propuesta sigue abierta: vacía no se une.
-- name: ReapplyCloseEmptied :exec
UPDATE proposals SET state = 'closed', closed_by = sqlc.arg(closed_by)::text, close_reason = 'author', closed_at = now(), updated_at = now(),
       pending_approval = NULL, pending_by_id = NULL, pending_by_name = NULL, pending_at = NULL
WHERE state = 'open' AND id = (SELECT proposal_id FROM proposal_revisions WHERE proposal_revisions.id = sqlc.arg(revision_id));

-- Y su tronco corto se da por cerrado; el de jig lo cierra después el vigilante (closeLeftOpen).
-- name: ReapplyCloseEmptiedTrunk :exec
UPDATE proposal_trunks SET closed_at = now(), close_reason = 'proposal_closed', updated_at = now()
WHERE closed_at IS NULL AND proposal_id = (SELECT proposal_id FROM proposal_revisions WHERE proposal_revisions.id = sqlc.arg(revision_id));

-- Lo que la base restaurada todavía no tenía borrado, antes de eliminarlo: con lo que cuenta en la cuota (held_bytes).
-- name: ReapplyDeleteComment :exec
UPDATE conv_comments SET deleted_at = now(), deleted_by = sqlc.arg(deleted_by)::text, held_bytes = sqlc.narg(held_bytes)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- Una página de la wiki que en la base restaurada todavía no estaba borrada: se marca antes de eliminar su texto, y así el
-- disparador quita la fila entera, como al eliminarla.
-- name: ReapplyDeleteWikiPage :exec
UPDATE wiki_pages SET deleted_at = now() WHERE comment_id = sqlc.arg(comment_id) AND deleted_at IS NULL;

-- El motivo de la versión vigente, cuando es la que se había eliminado (las demás las vacía un disparador).
-- name: ReapplyWikiNote :exec
UPDATE wiki_revisions r SET note = '' FROM wiki_pages p
WHERE p.comment_id = sqlc.arg(comment_id) AND r.page_id = p.id AND r.rev = sqlc.arg(rev);

-- name: ReapplyIssueTitle :exec
UPDATE issues SET title = sqlc.arg(title) WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number);

-- name: ReapplyProposalTitle :exec
UPDATE proposals SET title = sqlc.arg(title) WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number);

-- Un proyecto borrado del todo que un respaldo trajo de vuelta queda cerrado, sin borrar nada: es la duda de identidad (privado,
-- fuera de las listas, sin tokens de jig, espejos en pausa) más restore_closed_at, que además cierra a sus dueños. taken: otra
-- fila usa ese nombre de jig, así que el nombre no se bloquea.
-- name: CloseRestoredProject :execrows
UPDATE projects SET restore_closed_at = now(), jigd_doubt_visibility = COALESCE(jigd_doubt_visibility, visibility),
    visibility = 'private', jigd_doubt_ms = COALESCE(jigd_doubt_ms, 0), jigd_doubt_taken = sqlc.arg(taken)
WHERE id = sqlc.arg(id) AND restore_closed_at IS NULL;

-- Salvado: se abre la puerta a sus dueños. La duda la levanta después la comprobación de identidad, si jig tiene el mismo.
-- name: ReopenRestoredProject :execrows
UPDATE projects SET restore_closed_at = NULL WHERE id = sqlc.arg(id) AND restore_closed_at IS NOT NULL;

-- name: ListRestoreClosedProjects :many
SELECT p.id, p.org_id, p.slug, p.jigd_project, o.slug AS org_slug FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.restore_closed_at IS NOT NULL ORDER BY o.slug, p.slug;

-- El proyecto que un respaldo anterior trajo de vuelta, por su identificador: otro con el mismo nombre tiene otro.
-- name: ReapplyDeleteProject :execrows
DELETE FROM projects WHERE id = sqlc.arg(id);

-- Antes de volver a borrar en jig: ¿alguna fila sigue siendo de ese proyecto de jig?
-- name: ProjectHasJigID :one
SELECT EXISTS (SELECT 1 FROM projects WHERE jigd_project_id = sqlc.arg(jigd_project_id)::text);
