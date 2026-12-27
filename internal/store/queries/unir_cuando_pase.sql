-- «Unir cuando pase» (internal/proposals/automerge.go).

-- name: UpsertProposalAutoMerge :exec
INSERT INTO proposal_auto_merges (proposal_id, project_id, rev, title_hash, requested_by, token_id, session_id, close_projects, close_numbers, grant_id, app_scope)
VALUES (sqlc.arg(proposal_id), sqlc.arg(project_id), sqlc.arg(rev), sqlc.arg(title_hash), sqlc.arg(requested_by), sqlc.narg(token_id),
        sqlc.narg(session_id), sqlc.arg(close_projects)::uuid[], sqlc.arg(close_numbers)::integer[], sqlc.narg(grant_id), sqlc.narg(app_scope))
ON CONFLICT (proposal_id) DO UPDATE SET rev = EXCLUDED.rev, title_hash = EXCLUDED.title_hash, requested_by = EXCLUDED.requested_by,
    token_id = EXCLUDED.token_id, session_id = EXCLUDED.session_id, close_projects = EXCLUDED.close_projects,
    close_numbers = EXCLUDED.close_numbers, grant_id = EXCLUDED.grant_id, app_scope = EXCLUDED.app_scope, created_at = now();

-- name: GetProposalAutoMerge :one
SELECT a.*, p.number, u.handle AS requested_handle
FROM proposal_auto_merges a
JOIN proposals p ON p.id = a.proposal_id
JOIN users u ON u.id = a.requested_by
WHERE a.proposal_id = $1;

-- name: ListProposalAutoMergesAmong :many
-- Cuáles de estas propuestas (una página de la lista) tienen la unión pedida: una consulta para todas.
SELECT proposal_id FROM proposal_auto_merges WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND proposal_id = ANY(sqlc.arg(ids)::uuid[]);

-- name: DeleteProposalAutoMerge :execrows
DELETE FROM proposal_auto_merges WHERE proposal_id = $1;

-- name: DeleteProposalAutoMergeAt :execrows
-- Solo esa petición: si entretanto se volvió a pedir, la nueva se queda.
DELETE FROM proposal_auto_merges WHERE proposal_id = sqlc.arg(proposal_id) AND created_at = sqlc.arg(created_at);

-- name: ListDueProposalAutoMerges :many
-- Las que ya tienen algo decidido: la propuesta dejó de estar para unirse, hay un choque, la versión no entró en su tronco, o el
-- tronco de esa versión está en verde o con incidente (seen es «punta/verde/incidente», proposals.ReconcileTrunks).
SELECT a.proposal_id FROM proposal_auto_merges a
JOIN proposals p ON p.id = a.proposal_id
WHERE a.project_id = $1
  AND (p.state <> 'open' OR p.draft OR p.pending_approval IS NOT NULL OR p.rev <> a.rev
       OR EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = a.rev AND k.state = 'fail'
                    AND k.name IN ('aplica', 'tronco-sync'))
       OR EXISTS (SELECT 1 FROM proposal_trunks t WHERE t.proposal_id = p.id AND t.closed_at IS NULL AND t.rev = a.rev
                    AND (t.seen LIKE '%/true'
                         OR CASE WHEN split_part(t.seen, '/', 2) ~ '^[0-9]+$' THEN split_part(t.seen, '/', 2)::bigint >= t.tip ELSE false END)))
ORDER BY a.created_at
LIMIT 100;

-- name: ListProjectsWithProposalsToAttend :many
-- Los proyectos con una unión pedida o con una versión que todavía no se ha intentado subir a su tronco (como
-- ListProposalsWithoutTrunkTry): lo que les falta no llega por el diario de jig. Lo pregunta el vigilante, una vez para todos.
SELECT pr.id FROM projects pr
WHERE pr.jigd_unlinked_name IS NULL AND pr.jigd_doubt_ms IS NULL
  AND (EXISTS (SELECT 1 FROM proposal_auto_merges a WHERE a.project_id = pr.id)
       OR EXISTS (SELECT 1 FROM proposals p
                  WHERE p.project_id = pr.id AND p.state = 'open' AND NOT p.draft AND p.pending_approval IS NULL
                    AND NOT EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'tronco-sync')));

-- name: ListProposalAutoMergesRequestedBy :many
-- Las que me esperan en «Para mirar»: las que pedí yo o un agente del que respondo, todavía abiertas y en la versión pedida. Cruza
-- proyectos: quien llama enseña solo las de los proyectos que la persona puede ver, y con projects las pide antes del corte.
SELECT a.project_id, p.number, p.title, a.rev, a.requested_by, u.handle AS requested_handle
FROM proposal_auto_merges a
JOIN proposals p ON p.id = a.proposal_id
JOIN users u ON u.id = a.requested_by
WHERE (a.requested_by = sqlc.arg(me)::uuid OR (u.kind = 'agent' AND u.responsible_user_id = sqlc.arg(me)::uuid))
  AND p.state = 'open' AND p.rev = a.rev
  AND (sqlc.narg(projects)::uuid[] IS NULL OR a.project_id = ANY(sqlc.narg(projects)::uuid[]))
ORDER BY a.created_at, p.number
LIMIT 100;
