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
INSERT INTO environments (project_id, name, url, position, people_only, needs_approval, verified_only, wait_minutes, window_days, window_from, window_to, window_zone, respects_freeze, approvals_required, expire_hours, one_at_a_time, requires_previous, released_only, approver_ids, approver_team_ids, auto_request, variables, public_badge, run_timeout_minutes, deployer_team_ids, previous_minutes, auto_rollback, authors_excluded)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28) RETURNING *;

-- name: UpdateEnvironment :one
UPDATE environments SET url = $3, position = $4, people_only = $5, needs_approval = $6, verified_only = $7,
  wait_minutes = $8, window_days = $9, window_from = $10, window_to = $11, window_zone = $12, respects_freeze = $13,
  approvals_required = $14, expire_hours = $15, one_at_a_time = $16, requires_previous = $17, released_only = $18,
  approver_ids = $19, approver_team_ids = $20, auto_request = $21, variables = $22, public_badge = $23, run_timeout_minutes = $24, deployer_team_ids = $25, previous_minutes = $26, auto_rollback = $27, authors_excluded = $28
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
INSERT INTO deployments (project_id, environment_id, tx, state, rollback, log_url, note, requested_by_id, requested_by, requested_agent, token_name, responsible_ids, replaces_tx, not_before)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING *;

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
  replaces_tx = COALESCE(sqlc.narg(replaces_tx)::bigint, replaces_tx),
  started_at = CASE WHEN sqlc.arg(state)::text = 'en_curso' THEN now() ELSE started_at END,
  finished_at = CASE WHEN sqlc.arg(state)::text IN ('correcto', 'fallido', 'rechazado', 'cancelado') THEN now() ELSE finished_at END
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = ANY(sqlc.arg(from_states)::text[])
RETURNING *;

-- name: SetDeploymentHeld :execrows
-- held: autorizado y esperando (espera programada, ventana o congelación); al soltarlo se avisa una sola vez.
UPDATE deployments SET held = sqlc.arg(held)::boolean
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'autorizado' AND held <> sqlc.arg(held)::boolean;

-- name: ListHeldDeployments :many
SELECT * FROM deployments WHERE held AND state = 'autorizado' ORDER BY created_at, id LIMIT 200;

-- name: SkipDeploymentWait :one
UPDATE deployments SET skipped_by = sqlc.arg(skipped_by)::text, skipped_at = now(), held = false
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state IN ('pedido', 'autorizado') AND skipped_at IS NULL
RETURNING *;

-- name: AddDeploymentApproval :one
-- Un visto bueno de una persona sobre un pedido que todavía espera; la misma persona cuenta una vez.
UPDATE deployments SET approved_by_ids = array_append(approved_by_ids, sqlc.arg(user_id)::uuid)
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'pedido' AND NOT (sqlc.arg(user_id)::uuid = ANY(approved_by_ids))
RETURNING *;

-- name: ListRequestedDeployments :many
-- Los pedidos sin decidir de cualquier proyecto, los que hace más que no se recuerdan primero.
SELECT * FROM deployments WHERE state = 'pedido' ORDER BY COALESCE(reminded_at, created_at), id LIMIT 200;

-- name: MarkDeploymentReminded :execrows
UPDATE deployments SET reminded_at = sqlc.arg(at)::timestamptz
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND state = 'pedido' AND COALESCE(reminded_at, created_at) <= sqlc.arg(before)::timestamptz;

-- name: SupersedeDeployments :many
-- En un entorno de uno a la vez, un pedido nuevo cancela lo que esperaba de otro @N (lo que está en curso sigue).
UPDATE deployments SET state = 'cancelado', finished_at = now(), held = false, outcome_note = sqlc.arg(note)::text
WHERE project_id = sqlc.arg(project_id) AND environment_id = sqlc.arg(environment_id) AND state IN ('pedido', 'autorizado') AND tx <> sqlc.arg(tx)::bigint
RETURNING *;

-- name: ListDeploymentDecisions :many
-- El historial de decisiones: vistos buenos, rechazos, esperas saltadas, caducados y sustituidos. Los de antes de «kind» se
-- reconocen porque los escribió quien decidió.
SELECT e.id, e.deployment_id, e.kind, e.state, e.actor, e.token_name, e.note, e.created_at,
       d.tx, d.requested_by, d.requested_agent, d.created_at AS requested_at, env.name AS environment
FROM deployment_events e
JOIN deployments d ON d.id = e.deployment_id
JOIN environments env ON env.id = d.environment_id
WHERE e.project_id = sqlc.arg(project_id)
  AND (e.kind <> '' OR (e.state IN ('autorizado', 'rechazado') AND e.actor_id = d.decided_by_id))
  AND (sqlc.narg(environment_id)::uuid IS NULL OR d.environment_id = sqlc.narg(environment_id)::uuid)
  AND (sqlc.narg(before_id)::bigint IS NULL OR e.id < sqlc.narg(before_id)::bigint)
ORDER BY e.id DESC LIMIT sqlc.arg(max_rows);

-- name: HasPublishedReleaseAt :one
-- offered_only: las retiradas no cuentan.
SELECT EXISTS (SELECT 1 FROM releases WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx)::bigint AND trunk = 'principal' AND state = 'published'
  AND (NOT sqlc.arg(offered_only)::boolean OR withdrawn_at IS NULL));

-- name: ListRunningDeployments :many
-- Lo que está en curso en entornos con límite, lo más viejo primero.
SELECT d.* FROM deployments d JOIN environments e ON e.id = d.environment_id
WHERE d.state = 'en_curso' AND e.run_timeout_minutes > 0 AND e.removed_at IS NULL
ORDER BY d.started_at, d.id LIMIT 500;

-- name: ListAutoEnvironments :many
SELECT * FROM environments WHERE auto_request <> '' AND removed_at IS NULL ORDER BY project_id, position, name LIMIT 500;

-- name: ListAutoRollbackEnvironments :many
SELECT * FROM environments WHERE auto_rollback AND removed_at IS NULL ORDER BY project_id, position, name LIMIT 500;

-- name: CountRollbacksSince :one
-- Las vueltas atrás pedidas en ese entorno desde entonces, en cualquier estado.
SELECT count(*) FROM deployments WHERE project_id = $1 AND environment_id = $2 AND rollback AND created_at >= sqlc.arg(since)::timestamptz;

-- name: LastRequestedTx :one
-- El @N más alto que se ha pedido en ese entorno, en cualquier estado: lo que se pide solo no insiste.
SELECT COALESCE(max(tx), 0)::bigint FROM deployments WHERE project_id = $1 AND environment_id = $2;

-- name: LatestReleaseTx :one
-- El @N de la publicada que llega más lejos; 0 si esa está retirada: retirarla no vuelve sola a una anterior.
SELECT COALESCE((SELECT CASE WHEN withdrawn_at IS NULL THEN tx ELSE 0 END FROM releases
    WHERE project_id = $1 AND trunk = 'principal' AND state = 'published' AND NOT prerelease
    ORDER BY tx DESC, (withdrawn_at IS NULL) DESC LIMIT 1), 0)::bigint;

-- name: LockEnvironment :execrows
UPDATE environments SET locked_at = now(), locked_by_id = sqlc.arg(locked_by_id), lock_reason = sqlc.arg(reason)::text
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND removed_at IS NULL AND locked_at IS NULL;

-- name: UnlockEnvironment :execrows
UPDATE environments SET locked_at = NULL, locked_by_id = NULL, lock_reason = ''
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND locked_at IS NOT NULL;

-- name: CancelEnvironmentDeployments :many
UPDATE deployments SET state = 'cancelado', finished_at = now()
WHERE project_id = $1 AND environment_id = $2 AND state IN ('pedido', 'autorizado', 'en_curso')
RETURNING *;

-- name: InsertDeploymentEvent :exec
INSERT INTO deployment_events (deployment_id, project_id, state, actor_id, actor, token_name, note, kind)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: ListDeploymentEvents :many
SELECT * FROM deployment_events WHERE project_id = $1 AND deployment_id = $2 ORDER BY id;

-- name: RevertsFrom :many
-- Las reversiones de ese cambio en adelante, la más nueva primero: también las reversiones de reversiones y las propuestas
-- «Deshacer #N» unidas (proposal_undos), que jig guarda como un `land` cualquiera. Y las reversiones
-- declaradas, que el índice guarda como `import` con su of_tx: dicen qué está revertido, y lo que cuenta actividad o incidentes
-- sigue mirando solo `revert`.
SELECT t.tx, t.of_tx FROM trunk_index t WHERE t.project_id = $1 AND t.kind = 'revert' AND t.of_tx >= sqlc.arg(since)::bigint
UNION ALL
SELECT d.tx, d.of_tx FROM trunk_index d WHERE d.project_id = $1 AND d.kind = 'import' AND d.of_tx >= sqlc.arg(since)::bigint
UNION ALL
SELECT u.tx, u.of_tx FROM proposal_undos u WHERE u.project_id = $1 AND u.of_tx >= sqlc.arg(since)::bigint
ORDER BY 1 DESC;

-- name: PurgeDeploymentsSince :exec
-- Al desligar de jig (accounts/identidad.go): lo apuntado desde que el proyecto de jig se volvió a crear habla de otros @N.
DELETE FROM deployments WHERE project_id = sqlc.arg(project_id)::uuid AND created_at >= to_timestamp(sqlc.arg(since_ms)::bigint / 1000.0);

-- name: PresentSince :one
-- Desde cuándo está ese @N (o uno posterior) en el entorno sin interrupción; nulo si no está.
SELECT min(d.finished_at)::timestamptz FROM deployments d
WHERE d.project_id = sqlc.arg(project_id)::uuid AND d.environment_id = sqlc.arg(environment_id)::uuid AND d.state = 'correcto' AND d.tx >= sqlc.arg(tx)::bigint
  AND d.finished_at > COALESCE((SELECT max(x.finished_at) FROM deployments x
    WHERE x.project_id = sqlc.arg(project_id)::uuid AND x.environment_id = sqlc.arg(environment_id)::uuid AND x.state = 'correcto' AND x.tx < sqlc.arg(tx)::bigint), '-infinity'::timestamptz);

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

-- name: EnvironmentFloor :one
-- Lo puesto en un entorno: lo último que acabó bien (un despliegue apuntado o una tarea que declara el entorno) y, si es más
-- nuevo, lo que se está poniendo. 0: nada.
SELECT COALESCE(GREATEST(
    (SELECT u.tx FROM (
        SELECT d.tx, d.finished_at AS at FROM deployments d JOIN environments e ON e.id = d.environment_id
        WHERE d.project_id = sqlc.arg(project_id) AND e.name = sqlc.arg(environment)::text AND e.removed_at IS NULL AND d.state = 'correcto'
        UNION ALL
        SELECT m.tx, m.at FROM task_marks m WHERE m.project_id = sqlc.arg(project_id) AND m.kind = 'deploy:' || sqlc.arg(environment)::text
    ) u ORDER BY u.at DESC LIMIT 1),
    (SELECT max(d.tx) FROM deployments d JOIN environments e ON e.id = d.environment_id
     WHERE d.project_id = sqlc.arg(project_id) AND e.name = sqlc.arg(environment)::text AND e.removed_at IS NULL AND d.state = 'en_curso'),
    (SELECT max(r.tx) FROM task_runs r WHERE r.project_id = sqlc.arg(project_id) AND r.environment = sqlc.arg(environment)::text AND r.state = 'running')
), 0)::bigint;

-- name: RetreatApproved :one
-- Si hay un pedido sin usar, con el visto bueno de una persona, para poner ese @N en el entorno sustituyendo a replaces.
SELECT EXISTS (
    SELECT 1 FROM deployments d JOIN environments e ON e.id = d.environment_id
    WHERE d.project_id = sqlc.arg(project_id) AND e.name = sqlc.arg(environment)::text AND e.removed_at IS NULL
      AND d.state = 'autorizado' AND d.tx = sqlc.arg(tx) AND d.replaces_tx = sqlc.arg(replaces)::bigint
);

-- name: OldestDeploymentSince :one
SELECT created_at FROM deployments WHERE project_id = $1 AND created_at > sqlc.arg(since)::timestamptz ORDER BY created_at LIMIT 1;

-- name: ListEnvironmentsAcross :many
-- Los entornos de varios proyectos con lo que tiene cada uno. Quien llama da solo proyectos cuyos despliegues se pueden ver.
SELECT e.project_id, e.name, e.url, e.locked_at, e.lock_reason,
  COALESCE(c.tx, 0)::bigint AS tx, c.finished_at, COALESCE(c.requested_by, '')::text AS requested_by,
  (SELECT count(*) FROM deployments w WHERE w.environment_id = e.id AND w.state = 'pedido')::bigint AS waiting,
  COALESCE((SELECT max(r.tx) FROM deployments r WHERE r.environment_id = e.id AND r.state = 'en_curso'), 0)::bigint AS running
FROM environments e
LEFT JOIN LATERAL (SELECT d.tx, d.finished_at, d.requested_by FROM deployments d
  WHERE d.environment_id = e.id AND d.state = 'correcto' ORDER BY d.finished_at DESC, d.created_at DESC LIMIT 1) c ON true
WHERE e.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND e.removed_at IS NULL
ORDER BY e.project_id, e.position, e.name
LIMIT sqlc.arg(max_rows);
