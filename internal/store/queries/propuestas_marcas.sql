-- name: ListProposalListChecks :many
-- Lo último que se comprobó de la versión actual de las propuestas de una página de la lista, para marcarlas. Los borradores,
-- las cerradas y las comprobaciones de versiones anteriores no cuentan.
SELECT k.proposal_id, k.name, k.state
FROM proposals p JOIN proposal_checks k ON k.proposal_id = p.id AND k.rev = p.rev
WHERE p.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND p.id = ANY(sqlc.arg(ids)::uuid[])
  AND p.state = 'open' AND NOT p.draft AND k.name IN ('aplica', 'verde');
