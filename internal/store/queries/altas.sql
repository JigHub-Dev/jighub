-- name: LockCreations :exec
-- Hasta el fin de la transacción: dos altas a la vez no se saltan el cupo de quien responde de ellas.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:altas:' || current_schema() || ':' || sqlc.arg(subject)::uuid::text, 0));

-- name: PruneCreations :exec
DELETE FROM project_creations WHERE subject = sqlc.arg(subject) AND created_at <= sqlc.arg(before);

-- name: CreationExists :one
SELECT EXISTS (SELECT 1 FROM project_creations WHERE ref = $1);

-- name: ListCreationTimes :many
SELECT created_at FROM project_creations WHERE subject = sqlc.arg(subject) AND created_at > sqlc.arg(since) ORDER BY created_at;

-- name: AddCreation :exec
INSERT INTO project_creations (ref, subject, created_at) VALUES ($1, $2, $3);

-- name: DropCreation :exec
DELETE FROM project_creations WHERE ref = $1;

-- Una sola alta a la vez mientras se mira el tope de cuentas: dos simultáneas verían el mismo hueco.
-- name: LockAccountCreation :exec
SELECT pg_advisory_xact_lock(hashtextextended('jighub:cuentas:' || current_schema(), 0));
