-- Facetas de Explorar (migración 20261231120000_explorar_facetas.sql): lenguajes y licencia de cada proyecto, derivados del
-- índice de rutas. Los escribe index.RefreshFacets; Explorar los lee en community.Explore.

-- name: GetProjectFacets :one
SELECT * FROM project_facets WHERE project_id = $1;

-- name: UpsertProjectFacets :exec
INSERT INTO project_facets (project_id, tip, languages, license, computed_at)
VALUES ($1, $2, $3, $4, now())
ON CONFLICT (project_id) DO UPDATE SET tip = EXCLUDED.tip, languages = EXCLUDED.languages, license = EXCLUDED.license, computed_at = now();

-- name: FacetFiles :many
-- Los archivos que existen en el tronco según el índice de rutas, con su tamaño (path_current: sin recorrer la historia).
SELECT path, size FROM path_current WHERE project_id = $1 AND live ORDER BY path;
