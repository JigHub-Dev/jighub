-- Propiedades de los proyectos de una organización (internal/accounts/propiedades.go,
-- docs/diseno/propiedades-de-proyecto.md). Un valor solo cuenta si su propiedad es de la organización del proyecto: cada
-- consulta que lo pone o lo lee lo comprueba.

-- name: ListOrgProperties :many
SELECT * FROM org_properties WHERE org_id = $1 ORDER BY lower(name), id;

-- name: GetOrgProperty :one
SELECT * FROM org_properties WHERE id = $1 AND org_id = $2;

-- name: CountOrgProperties :one
SELECT count(*)::integer FROM org_properties WHERE org_id = $1;

-- name: InsertOrgProperty :one
INSERT INTO org_properties (org_id, name, kind, options, required, default_value)
VALUES (sqlc.arg(org_id), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(options)::text[], sqlc.arg(required), sqlc.arg(default_value))
RETURNING *;

-- name: UpdateOrgProperty :one
UPDATE org_properties SET name = sqlc.arg(name), options = sqlc.arg(options)::text[],
    required = sqlc.arg(required), default_value = sqlc.arg(default_value)
WHERE id = sqlc.arg(id) AND org_id = sqlc.arg(org_id)
RETURNING *;

-- name: DeleteOrgProperty :execrows
DELETE FROM org_properties WHERE id = $1 AND org_id = $2;

-- Un valor de la lista que solo cambia de mayúsculas sigue siendo el mismo.
-- name: RenamePropertyValue :exec
UPDATE project_property_values SET value = sqlc.arg(new_value)
WHERE property_id = sqlc.arg(property_id) AND value = sqlc.arg(old_value);

-- name: DeletePropertyValuesNotIn :execrows
DELETE FROM project_property_values
WHERE property_id = sqlc.arg(property_id) AND NOT (value = ANY (sqlc.arg(keep)::text[]));

-- name: ListProjectPropertyValues :many
SELECT v.project_id, v.property_id, v.value
FROM project_property_values v
JOIN org_properties d ON d.id = v.property_id
JOIN projects p ON p.id = v.project_id AND p.org_id = d.org_id
WHERE d.org_id = sqlc.arg(org_id) AND v.project_id = ANY (sqlc.arg(project_ids)::uuid[]);

-- name: SetProjectPropertyValue :execrows
INSERT INTO project_property_values (project_id, property_id, value)
SELECT p.id, d.id, sqlc.arg(value)::text
FROM projects p JOIN org_properties d ON d.org_id = p.org_id
WHERE p.id = sqlc.arg(project_id) AND d.id = sqlc.arg(property_id)
ON CONFLICT (project_id, property_id) DO UPDATE SET value = EXCLUDED.value, updated_at = now();

-- name: DeleteProjectPropertyValue :execrows
DELETE FROM project_property_values WHERE project_id = $1 AND property_id = $2;
