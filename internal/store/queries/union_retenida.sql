-- Uniones que una zona protegida retuvo (internal/proposals/aprobar.go).

-- name: UpsertProposalHeldMerge :exec
INSERT INTO proposal_held_merges (proposal_id, project_id, approval, rev, trunk, auto, overridden, token_id, session_id, grant_id, policy_id, app_scope)
VALUES (sqlc.arg(proposal_id), sqlc.arg(project_id), sqlc.arg(approval), sqlc.arg(rev), sqlc.arg(trunk), sqlc.arg(auto),
        sqlc.arg(overridden)::uuid[], sqlc.narg(token_id), sqlc.narg(session_id), sqlc.narg(grant_id), sqlc.narg(policy_id), sqlc.narg(app_scope))
ON CONFLICT (proposal_id) DO UPDATE SET approval = EXCLUDED.approval, rev = EXCLUDED.rev, trunk = EXCLUDED.trunk, auto = EXCLUDED.auto,
    overridden = EXCLUDED.overridden, token_id = EXCLUDED.token_id, session_id = EXCLUDED.session_id, grant_id = EXCLUDED.grant_id,
    policy_id = EXCLUDED.policy_id, app_scope = EXCLUDED.app_scope, created_at = now();

-- name: GetProposalHeldMerge :one
SELECT * FROM proposal_held_merges WHERE proposal_id = sqlc.arg(proposal_id) AND approval = sqlc.arg(approval);

-- name: DeleteProposalHeldMerge :exec
DELETE FROM proposal_held_merges WHERE proposal_id = sqlc.arg(proposal_id) AND approval = sqlc.arg(approval);

-- name: GetOAuthGrantOfToken :one
-- El permiso de una aplicación conectada del que salió ese token de acceso: el token caduca, el permiso es lo que se revoca.
SELECT grant_id FROM oauth_tokens WHERE id = $1;
