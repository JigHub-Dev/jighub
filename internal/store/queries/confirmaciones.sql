-- Qué @N es cada confirmación del origen de un proyecto importado (internal/onboarding/confirmaciones.go).

-- name: AddSourceCommits :exec
INSERT INTO source_commits (project_id, sha, tx, exact)
SELECT @project_id::uuid, unnest(@shas::text[]), unnest(@txs::bigint[]), unnest(@exacts::boolean[])
ON CONFLICT (project_id, sha) DO NOTHING;

-- name: ListSourceCommits :many
SELECT sha, tx, exact FROM source_commits WHERE project_id = $1;
