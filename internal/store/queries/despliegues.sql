-- Entornos y despliegues (internal/deployments, docs/diseno/despliegues.md).

-- name: ListEnvironments :many
SELECT * FROM environments WHERE project_id = $1 AND removed_at IS NULL ORDER BY position, name;

-- name: ListAllEnvironments :many
-- Con los quitados: su historial sigue y hay que saber cómo se llamaban.
SELECT * FROM environments WHERE project_id = $1 ORDER BY position, name;

-- name: GetEnvironment :one
SELECT * FROM environments WHERE project_id = $1 AND name = $2 AND removed_at IS NULL;

-- name: LockEnvironments :exec
-- El tope de entornos y el de despliegues por día se comprueban y se escriben de uno en uno por proyecto.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:entornos:' || sqlc.arg(project_id)::uuid::text, 0));

-- name: CountEnvironments :one
SELECT count(*) FROM environments WHERE project_id = $1 AND removed_at IS NULL;

-- name: InsertEnvironment :one
INSERT INTO environments (project_id, name, url, position, people_only, needs_approval, verified_only)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: UpdateEnvironment :one
UPDATE environments SET url = $3, position = $4, people_only = $5, needs_approval = $6, verified_only = $7
WHERE project_id = $1 AND id = $2 AND removed_at IS NULL RETURNING *;

-- name: RemoveEnvironment :execrows
UPDATE environments SET removed_at = now() WHERE project_id = $1 AND id = $2 AND removed_at IS NULL;

-- name: ListDeployers :many
SELECT d.environment_id, d.user_id, u.handle FROM environment_deployers d JOIN users u ON u.id = d.user_id
WHERE d.project_id = $1 ORDER BY lower(u.handle);

-- name: ClearDeployers :exec
DELETE FROM environment_deployers WHERE project_id = $1 AND environment_id = $2;

-- name: AddDeployer :exec
INSERT INTO environment_deployers (environment_id, project_id, user_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: IsDeployer :one
SELECT EXISTS (SELECT 1 FROM environment_deployers WHERE project_id = $1 AND environment_id = $2 AND user_id = $3);

-- name: CountDeploymentsSince :one
SELECT count(*) FROM deployments WHERE project_id = $1 AND created_at > sqlc.arg(since)::timestamptz;

-- name: InsertDeployment :one
INSERT INTO deployments (project_id, environment_id, tx, state, rollback, log_url, note, requested_by_id, requested_by, requested_agent, token_name, responsible_ids)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING *;

-- name: GetDeployment :one
SELECT * FROM deployments WHERE project_id = $1 AND id = $2;

-- name: ListDeployments :many
SELECT * FROM deployments WHERE project_id = $1
  AND (sqlc.narg(environment_id)::uuid IS NULL OR environment_id = sqlc.narg(environment_id)::uuid)
  AND (sqlc.narg(before_at)::timestamptz IS NULL OR (created_at, id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(max_rows);

-- name: ListOpenDeployments :many
SELECT * FROM deployments WHERE project_id = $1 AND state IN ('pedido', 'autorizado', 'en_curso')
ORDER BY created_at DESC, id DESC LIMIT 50;

-- name: CurrentDeployments :many
-- Lo que hay en cada entorno: el último despliegue que acabó bien.
SELECT DISTINCT ON (environment_id) * FROM deployments WHERE project_id = $1 AND state = 'correcto'
ORDER BY environment_id, finished_at DESC, created_at DESC;

-- name: LastAttempts :many
-- El último intento que acabó en cada entorno, bien o mal. Lo cancelado y lo rechazado no se cuentan como intento.
SELECT DISTINCT ON (environment_id) * FROM deployments WHERE project_id = $1 AND state IN ('correcto', 'fallido')
ORDER BY environment_id, finished_at DESC, created_at DESC;

-- name: PreviousGoodDeployment :one
SELECT * FROM deployments WHERE project_id = $1 AND environment_id = $2 AND state = 'correcto' AND tx < sqlc.arg(below)::bigint
ORDER BY finished_at DESC, created_at DESC LIMIT 1;

-- name: AdvanceDeployment :one
-- Solo avanza desde los estados dados: dos cambios a la vez no se pisan. El registro y la nota del cierre se rellenan una vez.
UPDATE deployments SET
  state = sqlc.arg(state)::text,
  log_url = CASE WHEN log_url = '' THEN sqlc.arg(log_url)::text ELSE log_url END,
  outcome_note = CASE WHEN outcome_note = '' AND sqlc.arg(state)::text <> 'en_curso' THEN sqlc.arg(outcome_note)::text ELSE outcome_note END,
  decided_by_id = COALESCE(sqlc.narg(decided_by_id)::uuid, decided_by_id),
  decided_by = CASE WHEN sqlc.narg(decided_by_id)::uuid IS NULL THEN decided_by ELSE sqlc.arg(decided_by)::text END,
  decided_at = CASE WHEN sqlc.narg(decided_by_id)::uuid IS NULL THEN decided_at ELSE now() END,
  started_at = CASE WHEN sqlc.arg(state)::text = 'en_curso' THEN now() ELSE started_at END,
  finished_at = CASE WHEN sqlc.arg(state)::text IN ('correcto', 'fallido', 'rechazado', 'cancelado') THEN now() ELSE finished_at END
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = ANY(sqlc.arg(from_states)::text[])
RETURNING *;

-- name: CancelEnvironmentDeployments :many
UPDATE deployments SET state = 'cancelado', finished_at = now()
WHERE project_id = $1 AND environment_id = $2 AND state IN ('pedido', 'autorizado', 'en_curso')
RETURNING *;

-- name: InsertDeploymentEvent :exec
INSERT INTO deployment_events (deployment_id, project_id, state, actor_id, actor, token_name, note)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListDeploymentEvents :many
SELECT * FROM deployment_events WHERE project_id = $1 AND deployment_id = $2 ORDER BY id;

-- name: RevertsFrom :many
-- Las reversiones de ese cambio en adelante, la más nueva primero: también las reversiones de reversiones.
SELECT tx, of_tx FROM trunk_index WHERE project_id = $1 AND kind = 'revert' AND of_tx >= sqlc.arg(since)::bigint ORDER BY tx DESC;

-- name: PurgeDeploymentsSince :exec
-- Al desligar de jig (accounts/identidad.go): lo apuntado desde que el proyecto de jig se volvió a crear habla de otros @N.
DELETE FROM deployments WHERE project_id = sqlc.arg(project_id)::uuid AND created_at >= to_timestamp(sqlc.arg(since_ms)::bigint / 1000.0);

-- name: DeploymentBefore :one
-- El @N correcto que había en ese entorno justo antes de que terminara ese despliegue.
SELECT tx FROM deployments WHERE project_id = sqlc.arg(project_id)::uuid AND environment_id = sqlc.arg(environment_id)::uuid AND state = 'correcto'
  AND finished_at < (SELECT x.finished_at FROM deployments x WHERE x.project_id = sqlc.arg(project_id)::uuid AND x.id = sqlc.arg(id)::uuid)
ORDER BY finished_at DESC, created_at DESC LIMIT 1;

-- name: ListIssuesOfLands :many
-- Los issues que los cambios de ese rango dicen corregir («fixes #N»), se hayan cerrado ya o no.
SELECT i.number, i.title, i.state, l.tx
FROM issue_land_links l JOIN issues i ON i.project_id = l.project_id AND i.number = l.issue_number
WHERE l.project_id = sqlc.arg(project_id)::uuid AND l.rel = 'fixes' AND l.state <> 'skipped'
  AND l.tx > sqlc.arg(after_tx)::bigint AND l.tx <= sqlc.arg(to_tx)::bigint
  AND i.project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off) -- sección apagada
ORDER BY i.number, l.tx LIMIT 500;
