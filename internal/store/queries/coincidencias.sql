-- name: ListProposalOverlaps :many
-- Las otras abiertas del proyecto cuya versión actual toca algún archivo que toca la versión actual de esta, por su ruta o por
-- la que tenía antes de moverlo.
SELECT DISTINCT p.number, p.title, p.author_name, p.draft, c.path
FROM proposals mine
JOIN proposal_revisions mr ON mr.proposal_id = mine.id AND mr.rev = mine.rev
JOIN proposal_changes mc ON mc.revision_id = mr.id
JOIN proposals p ON p.project_id = mine.project_id AND p.state = 'open' AND p.id <> mine.id
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.rev = p.rev
JOIN proposal_changes c ON c.revision_id = r.id
     AND (c.path = mc.path OR c.path = mc.old_path OR c.old_path = mc.path OR (c.old_path <> '' AND c.old_path = mc.old_path))
WHERE mine.id = sqlc.arg(id)
ORDER BY p.number, c.path
LIMIT sqlc.arg(max_rows)::int;
