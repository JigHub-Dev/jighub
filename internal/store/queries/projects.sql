-- name: GetOrgBySlug :one
SELECT * FROM organizations WHERE slug = $1;

-- name: UpsertOrg :one
INSERT INTO organizations (slug, name, private) VALUES ($1, $2, $3)
ON CONFLICT (slug) DO UPDATE SET name = organizations.name RETURNING *;

-- name: AddOrgMember :exec
INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: IsOrgMember :one
SELECT EXISTS (SELECT 1 FROM org_members WHERE org_id = $1 AND user_id = $2);

-- name: ListProjects :many
SELECT * FROM projects WHERE org_id = $1 ORDER BY name;

-- name: GetProject :one
SELECT * FROM projects WHERE org_id = $1 AND slug = $2;

-- name: GetProjectByID :one
SELECT * FROM projects WHERE id = $1;

-- name: ListAllProjects :many
SELECT * FROM projects ORDER BY created_at;

-- name: EnsureProject :one
INSERT INTO projects (org_id, slug, name, jigd_project, visibility) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, jigd_project) DO UPDATE SET name = projects.name RETURNING *;

-- name: ListProjectsWithoutJigOrg :many
-- Los proyectos a los que jig no le consta su organización de ahora: el mismo valor que arman tokens.OrgResponsible y
-- tokens.JigOrg, para no preguntar el responsable de cada organización cada minuto. Los en duda no se le dicen.
SELECT p.* FROM projects p
LEFT JOIN org_origins oo ON oo.organization_id = p.org_id AND oo.personal
WHERE p.jigd_doubt_ms IS NULL
  AND p.jig_org IS DISTINCT FROM sqlc.arg(issuer)::text || ' ' ||
      CASE WHEN oo.organization_id IS NULL THEN 'org:org:' || p.org_id::text ELSE 'person:user:' || oo.created_by::text END
ORDER BY p.created_at;

-- name: SetProjectJigOrg :exec
UPDATE projects SET jig_org = $2 WHERE id = $1;
