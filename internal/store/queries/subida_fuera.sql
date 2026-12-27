-- Lo que la subida del código dejó fuera (internal/migrate/dejado_fuera.go).

-- name: GetUploadExcluded :one
SELECT total, files FROM project_upload_excluded WHERE project_id = $1;

-- name: UpsertUploadExcluded :exec
INSERT INTO project_upload_excluded (project_id, total, files) VALUES ($1, $2, $3)
ON CONFLICT (project_id) DO UPDATE SET total = excluded.total, files = excluded.files, reported_at = now();
