-- Claves filtradas (internal/claves). Ninguna consulta lee ni escribe el valor de una clave.

-- name: GetSecretSettings :one
SELECT * FROM secret_settings WHERE project_id = $1;

-- name: UpsertSecretSettings :exec
INSERT INTO secret_settings (project_id, detect, hold) VALUES (sqlc.arg(project_id), sqlc.arg(detect), sqlc.arg(hold))
ON CONFLICT (project_id) DO UPDATE SET detect = EXCLUDED.detect, hold = EXCLUDED.hold, updated_at = now();

-- name: ListHoldingProjects :many
-- Las filas de jighub de ese proyecto de jig que retienen.
SELECT p.* FROM projects p JOIN secret_settings s ON s.project_id = p.id
WHERE p.jigd_project = sqlc.arg(jigd_project) AND s.hold;

-- name: GetSecretScanState :one
SELECT * FROM secret_scan_state WHERE project_id = $1;

-- name: UpsertSecretScanState :exec
INSERT INTO secret_scan_state (project_id, jig_project, scanned_tip, scanned_path, history_next, history_path, skipped_binary,
    skipped_large, skipped_deps, fail_at, fail_count, unchecked, unchecked_count)
VALUES (sqlc.arg(project_id), sqlc.arg(jig_project), sqlc.arg(scanned_tip), sqlc.arg(scanned_path), sqlc.arg(history_next),
    sqlc.arg(history_path), sqlc.arg(skipped_binary), sqlc.arg(skipped_large), sqlc.arg(skipped_deps), sqlc.arg(fail_at),
    sqlc.arg(fail_count), sqlc.arg(unchecked), sqlc.arg(unchecked_count))
ON CONFLICT (project_id) DO UPDATE SET jig_project = EXCLUDED.jig_project, scanned_tip = EXCLUDED.scanned_tip,
    scanned_path = EXCLUDED.scanned_path,
    trunk_scans = CASE WHEN secret_scan_state.jig_project = EXCLUDED.jig_project THEN secret_scan_state.trunk_scans ELSE '{}'::jsonb END,
    history_next = EXCLUDED.history_next, history_path = EXCLUDED.history_path,
    skipped_binary = EXCLUDED.skipped_binary, skipped_large = EXCLUDED.skipped_large, skipped_deps = EXCLUDED.skipped_deps,
    fail_at = EXCLUDED.fail_at, fail_count = EXCLUDED.fail_count, unchecked = EXCLUDED.unchecked,
    unchecked_count = EXCLUDED.unchecked_count, updated_at = now();

-- name: SetSecretTrunkScans :exec
-- Hasta dónde se miró cada tronco que no es `principal`.
UPDATE secret_scan_state SET trunk_scans = sqlc.arg(trunk_scans) WHERE project_id = sqlc.arg(project_id);

-- name: InsertLeakedSecret :one
-- Sin fila de vuelta: ese valor ya estaba anotado.
INSERT INTO leaked_secrets (project_id, fingerprint, rule, path, line, tx, agent, human, hint, trunk)
VALUES (sqlc.arg(project_id), sqlc.arg(fingerprint), sqlc.arg(rule), sqlc.arg(path), sqlc.arg(line), sqlc.arg(tx), sqlc.arg(agent),
    sqlc.arg(human), sqlc.arg(hint), sqlc.arg(trunk))
ON CONFLICT (project_id, fingerprint) DO NOTHING
RETURNING *;

-- name: MoveLeakedSecretEarlier :execrows
-- La historia se revisa de lo nuevo a lo viejo: un valor ya anotado se mueve al @N más antiguo que lo metió, sin cambiar de
-- tronco (cada uno numera lo suyo). También pasa de retenido (tx 0) a entrado.
UPDATE leaked_secrets SET rule = sqlc.arg(rule), path = sqlc.arg(path), line = sqlc.arg(line), tx = sqlc.arg(tx),
    agent = sqlc.arg(agent), human = sqlc.arg(human), hint = sqlc.arg(hint), trunk = sqlc.arg(trunk)
WHERE project_id = sqlc.arg(project_id) AND fingerprint = sqlc.arg(fingerprint)
    AND (tx = 0 OR (trunk = sqlc.arg(trunk) AND tx > sqlc.arg(tx)) OR (sqlc.arg(trunk)::text = '' AND trunk <> ''));

-- name: GetLeakedSecretByFingerprint :one
SELECT * FROM leaked_secrets WHERE project_id = sqlc.arg(project_id) AND fingerprint = sqlc.arg(fingerprint);

-- name: GetLeakedSecret :one
SELECT * FROM leaked_secrets WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: ListLeakedSecrets :many
-- Primero lo abierto; dentro, lo más reciente. state y path vacíos y tx 0: sin filtrar; con tx, solo lo del tronco principal.
SELECT l.*, COALESCE(u.handle, '')::text AS state_by_handle
FROM leaked_secrets l LEFT JOIN users u ON u.id = l.state_by
WHERE l.project_id = sqlc.arg(project_id)
    AND (sqlc.arg(state)::text = '' OR l.state = sqlc.arg(state)::text)
    AND (sqlc.arg(path)::text = '' OR l.path = sqlc.arg(path)::text)
    AND (sqlc.arg(tx)::bigint = 0 OR (l.trunk = '' AND l.tx = sqlc.arg(tx)::bigint))
ORDER BY (l.state = 'open') DESC, l.found_at DESC, l.id
LIMIT sqlc.arg(max_rows);

-- name: CountLeakedSecrets :one
-- Los abiertos se cuentan aparte según entraran (tx > 0) o se retuvieran, que no llenan el mismo tope.
SELECT count(*)::bigint AS total, count(*) FILTER (WHERE state = 'open' AND tx > 0)::bigint AS open_count,
    count(*) FILTER (WHERE state = 'open' AND tx = 0)::bigint AS held_count
FROM leaked_secrets WHERE project_id = $1;

-- name: SetLeakedSecretState :one
UPDATE leaked_secrets SET state = sqlc.arg(state), state_by = sqlc.arg(state_by), state_at = now()
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id)
RETURNING *;

-- name: ListProjectRoleUserIDs :many
-- Las personas con un rol propio en el proyecto, directo o por un equipo (colaboradores de fuera incluidos).
SELECT pr.user_id::uuid AS user_id FROM project_roles_live pr WHERE pr.project_id = sqlc.arg(project_id)::uuid AND pr.user_id IS NOT NULL
UNION
SELECT tm.user_id FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id
WHERE pr.project_id = sqlc.arg(project_id)::uuid;
