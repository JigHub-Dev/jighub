-- name: GetTrunkSettings :one
SELECT * FROM trunk_settings WHERE project_id = $1;

-- name: UpsertTrunkSettings :one
INSERT INTO trunk_settings (project_id, per_owner, principal_purpose)
VALUES ($1, $2, $3)
ON CONFLICT (project_id) DO UPDATE SET per_owner = $2, principal_purpose = $3, updated_at = now()
RETURNING *;

-- name: UpsertTrunkOwner :exec
INSERT INTO trunk_owners (project_id, name, owner_kind, owner_id, owner_name, responsible_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (project_id, name) DO UPDATE SET owner_kind = $3, owner_id = $4, owner_name = $5, responsible_id = $6;

-- name: ListTrunkOwners :many
SELECT * FROM trunk_owners WHERE project_id = $1;

-- name: SetProtectedMarkers :exec
INSERT INTO trunk_settings (project_id, protected_markers) VALUES ($1, $2)
ON CONFLICT (project_id) DO UPDATE SET protected_markers = $2, updated_at = now();

-- name: ReplaceProtectedMarkers :execrows
-- Cambia la lista solo si sigue siendo la que se leyó: con 0 filas, alguien la cambió entre medias.
INSERT INTO trunk_settings (project_id, protected_markers) VALUES (sqlc.arg(project_id), sqlc.arg(patterns)::text[])
ON CONFLICT (project_id) DO UPDATE SET protected_markers = sqlc.arg(patterns)::text[], updated_at = now()
WHERE trunk_settings.protected_markers = sqlc.arg(seen)::text[];
