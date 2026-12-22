-- Redes desde las que se usa lo de una organización (docs/diseno/redes-de-organizacion.md). Sin fila, sin límite.

-- name: GetOrgNetworks :one
SELECT * FROM org_networks WHERE org_id = $1;

-- Lo que authz necesita de una vez: los rangos y si la cuenta tiene con qué entrar (miembro o rol en un proyecto suyo).
-- name: GetOrgNetworksFor :one
SELECT n.cidrs,
    (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = n.org_id AND m.user_id = sqlc.arg(user_id)::uuid)
     OR EXISTS (SELECT 1 FROM project_roles_live r JOIN projects p ON p.id = r.project_id
                WHERE p.org_id = n.org_id AND r.user_id = sqlc.arg(user_id)::uuid))::boolean AS tied
FROM org_networks n
WHERE n.org_id = sqlc.arg(org_id);

-- name: UpsertOrgNetworks :exec
INSERT INTO org_networks (org_id, cidrs, updated_by)
VALUES (sqlc.arg(org_id), sqlc.arg(cidrs), sqlc.arg(updated_by))
ON CONFLICT (org_id) DO UPDATE SET cidrs = EXCLUDED.cidrs, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: DeleteOrgNetworks :execrows
DELETE FROM org_networks WHERE org_id = $1;
