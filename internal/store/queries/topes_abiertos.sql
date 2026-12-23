-- Topes de cosas abiertas a la vez para quien no es del proyecto (migración *_topes_de_abiertos.sql). 0 = sin tope.

-- name: GetProjectOpenCaps :one
SELECT open_issues_max, open_proposals_max, open_discussions_max FROM project_interaction WHERE project_id = $1;

-- name: SetProjectOpenCaps :exec
INSERT INTO project_interaction (project_id, open_issues_max, open_proposals_max, open_discussions_max, updated_by, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (project_id) DO UPDATE SET open_issues_max = EXCLUDED.open_issues_max, open_proposals_max = EXCLUDED.open_proposals_max,
    open_discussions_max = EXCLUDED.open_discussions_max, updated_by = EXCLUDED.updated_by, updated_at = now();

-- Lo abierto cuenta junto: la persona (o la organización) que responde y todos sus agentes.

-- name: CountOpenIssuesOfResponsible :one
SELECT count(*)::bigint FROM issues i JOIN users u ON u.id = i.author_id
WHERE i.project_id = sqlc.arg(project_id) AND i.state = 'open'
    AND (u.id = sqlc.arg(account)::uuid OR u.responsible_user_id = sqlc.arg(account)::uuid OR u.responsible_org_id = sqlc.arg(account)::uuid);

-- name: CountOpenDiscussionsOfResponsible :one
SELECT count(*)::bigint FROM discussions d JOIN users u ON u.id = d.author_id
WHERE d.project_id = sqlc.arg(project_id) AND d.state = 'abierta' AND NOT d.hidden
    AND (u.id = sqlc.arg(account)::uuid OR u.responsible_user_id = sqlc.arg(account)::uuid OR u.responsible_org_id = sqlc.arg(account)::uuid);

-- ---- de toda la organización (migración *_topes_de_abiertos_de_org.sql) ----
-- Se suman a los del proyecto. Lo abierto se cuenta en todos los proyectos de la organización que quien no es del proyecto
-- puede ver y cerrar: fuera los privados, archivados, en cuarentena, con la sección apagada y aquellos donde tiene un rol.

-- name: GetOrgOpenCaps :one
SELECT open_issues_max, open_proposals_max, open_discussions_max FROM org_open_caps WHERE org_id = $1;

-- name: GetOrgOpenCapsOfProject :one
SELECT c.org_id, c.open_issues_max, c.open_proposals_max, c.open_discussions_max
FROM org_open_caps c JOIN projects p ON p.org_id = c.org_id WHERE p.id = $1;

-- name: SetOrgOpenCaps :exec
INSERT INTO org_open_caps (org_id, open_issues_max, open_proposals_max, open_discussions_max, updated_by, updated_at)
VALUES ($1, $2, $3, $4, $5, now())
ON CONFLICT (org_id) DO UPDATE SET open_issues_max = EXCLUDED.open_issues_max, open_proposals_max = EXCLUDED.open_proposals_max,
    open_discussions_max = EXCLUDED.open_discussions_max, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: CountOrgOpenIssuesOfResponsible :one
SELECT count(*)::bigint FROM issues i JOIN users u ON u.id = i.author_id JOIN projects p ON p.id = i.project_id
WHERE p.org_id = sqlc.arg(org_id) AND i.state = 'open' AND NOT p.issues_off
    AND p.visibility IN ('public', 'internal') AND p.archived_at IS NULL AND p.quarantined_at IS NULL
    AND (u.id = sqlc.arg(account)::uuid OR u.responsible_user_id = sqlc.arg(account)::uuid OR u.responsible_org_id = sqlc.arg(account)::uuid)
    AND NOT EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = p.id AND r.user_id = sqlc.arg(account)::uuid);

-- name: CountOrgOpenDiscussionsOfResponsible :one
SELECT count(*)::bigint FROM discussions d JOIN users u ON u.id = d.author_id JOIN projects p ON p.id = d.project_id
WHERE p.org_id = sqlc.arg(org_id) AND d.state = 'abierta' AND NOT d.hidden AND p.discussions_on
    AND p.visibility IN ('public', 'internal') AND p.archived_at IS NULL AND p.quarantined_at IS NULL
    AND (u.id = sqlc.arg(account)::uuid OR u.responsible_user_id = sqlc.arg(account)::uuid OR u.responsible_org_id = sqlc.arg(account)::uuid)
    AND NOT EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = p.id AND r.user_id = sqlc.arg(account)::uuid);

-- name: CountOrgOpenProposalsOfResponsible :one
SELECT count(*)::bigint FROM proposals pr JOIN users u ON u.id = pr.author_id JOIN projects p ON p.id = pr.project_id
WHERE p.org_id = sqlc.arg(org_id) AND pr.state = 'open'
    AND p.visibility IN ('public', 'internal') AND p.archived_at IS NULL AND p.quarantined_at IS NULL
    AND (u.id = sqlc.arg(account)::uuid OR u.responsible_user_id = sqlc.arg(account)::uuid OR u.responsible_org_id = sqlc.arg(account)::uuid)
    AND NOT EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = p.id AND r.user_id = sqlc.arg(account)::uuid);
