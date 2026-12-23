-- name: SetOrgDisplayName :exec
UPDATE organizations SET name = sqlc.arg(name) WHERE id = sqlc.arg(id);
