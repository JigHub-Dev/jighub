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
