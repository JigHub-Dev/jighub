-- name: GetOrgBySlug :one
SELECT * FROM organizations WHERE slug = $1;

-- name: UpsertOrg :one
INSERT INTO organizations (slug, name, private) VALUES ($1, $2, $3)
ON CONFLICT (slug) DO UPDATE SET name = organizations.name RETURNING *;

-- name: AddOrgMember :exec
-- El alta que hace la propia instalación (la primera dueña, la orden de terminal): queda como alta de la administración
-- (ProjectsOfOwn).
INSERT INTO org_members (org_id, user_id, role, added_by_admin) VALUES ($1, $2, $3, true) ON CONFLICT DO NOTHING;

-- name: IsOrgMember :one
SELECT EXISTS (SELECT 1 FROM org_members WHERE org_id = $1 AND user_id = $2);

-- name: ListProjects :many
SELECT * FROM projects WHERE org_id = $1 ORDER BY name;

-- name: GetProject :one
SELECT * FROM projects WHERE org_id = sqlc.arg(org_id) AND jighub_clave(slug) = jighub_clave(sqlc.arg(slug)::text);

-- name: GetProjectByID :one
SELECT * FROM projects WHERE id = $1;

-- name: SetProjectSections :one
-- Las secciones que se apagan (docs/diseno/secciones-del-proyecto.md). Solo cambia lo que se ve: no borra nada.
UPDATE projects SET issues_off = sqlc.arg(issues_off), wiki_off = sqlc.arg(wiki_off), discussions_on = sqlc.arg(discussions_on)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: SetProjectReadOnly :one
-- La wiki y las discusiones en solo lectura (docs/diseno/secciones-del-proyecto.md): se ven, no se escriben. No borra nada.
UPDATE projects SET wiki_read_only = sqlc.arg(wiki_read_only), discussions_read_only = sqlc.arg(discussions_read_only)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: ListAllProjects :many
SELECT * FROM projects ORDER BY created_at;

-- name: EnsureProject :one
INSERT INTO projects (org_id, slug, name, jigd_project, visibility) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, jigd_project) DO UPDATE SET name = projects.name RETURNING *;

-- name: ListProjectsWithoutJigOrg :many
-- Los proyectos a los que jig no le consta su organización de ahora: el mismo valor que arman tokens.OrgResponsible y
-- tokens.JigGroup, para no preguntar el responsable de cada organización cada minuto. Los en duda no se le dicen.
-- Un nombre de jig registrado en dos organizaciones (solo lo hace la administración) es de la fila más antigua, también
-- cuando esa ya está dicha y no sale en la lista: si no, el proyecto pasaría a las máquinas de la última.
SELECT p.* FROM projects p
LEFT JOIN org_origins oo ON oo.organization_id = p.org_id AND oo.personal
WHERE p.jigd_doubt_ms IS NULL
  AND p.jig_org IS DISTINCT FROM sqlc.arg(issuer)::text || ' ' ||
      CASE WHEN oo.organization_id IS NULL THEN 'org:org:' || p.org_id::text ELSE 'person:user:' || oo.created_by::text END
  AND NOT EXISTS (SELECT 1 FROM projects o WHERE o.jigd_project = p.jigd_project
      AND NOT o.jigd_doubt_taken -- en duda y el nombre ya es de otra fila: no cuenta
      AND (o.created_at, o.id) < (p.created_at, p.id))
ORDER BY p.created_at;

-- name: SetProjectJigOrg :exec
UPDATE projects SET jig_org = $2 WHERE id = $1;
