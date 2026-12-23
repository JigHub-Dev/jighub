-- name: ListProposalUnderDiffs :many
-- Las rutas y diffs de una versión, sin contenidos, para saber qué líneas suyas vigilar (internal/proposals/debajo.go). Un
-- diff de más de max_bytes no se carga: ese archivo se vigila entero.
SELECT path, old_path, op, (CASE WHEN octet_length(diff) <= sqlc.arg(max_bytes)::int THEN diff ELSE '' END)::text AS diff
FROM proposal_changes WHERE revision_id = sqlc.arg(revision_id) ORDER BY position LIMIT sqlc.arg(lim);

-- name: ListProposalPathsByNumber :many
-- Los archivos de la versión actual de una propuesta, con el nombre que tenían antes de moverlos: para filtrar sus eventos por
-- ruta (internal/webhooks/rutas.go y GET …/events).
SELECT c.path, c.old_path FROM proposals p
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.rev = p.rev
JOIN proposal_changes c ON c.revision_id = r.id
WHERE p.project_id = sqlc.arg(project_id) AND p.number = sqlc.arg(number)
ORDER BY c.position
LIMIT sqlc.arg(lim);

-- name: ListTxPaths :many
-- Lo que tocó un cambio de principal, según el índice de rutas.
SELECT path FROM path_touch WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx) ORDER BY path LIMIT sqlc.arg(lim);
