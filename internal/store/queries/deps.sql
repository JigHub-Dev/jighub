-- Dependencias (internal/deps, docs/diseno/DEPENDENCIAS.md): los archivos de bloqueo leídos, sus paquetes y los avisos de
-- fallos conocidos de cada proyecto.

-- name: GetDepsState :one
SELECT * FROM deps_state WHERE project_id = @project_id;

-- name: EnsureDepsState :exec
INSERT INTO deps_state (project_id) VALUES (@project_id) ON CONFLICT (project_id) DO NOTHING;

-- name: LockDepsState :one
-- Un cálculo a la vez por proyecto: el segundo espera aquí y ve lo que dejó el primero.
SELECT * FROM deps_state WHERE project_id = @project_id FOR UPDATE;

-- name: LockDepsProject :one
-- El proyecto sigue siendo el mismo de jig mientras se escribe: desligarlo o ponerlo en duda espera, y si ya pasó, no hay fila.
SELECT jigd_project, jigd_created_ms FROM projects
WHERE id = @project_id AND jigd_doubt_ms IS NULL AND jigd_unlinked_name IS NULL FOR SHARE;

-- name: SetDepsState :exec
UPDATE deps_state SET tx = @tx, osv_sync = @osv_sync, omitted = @omitted, alerts_omitted = @alerts_omitted, computed_at = now()
WHERE project_id = @project_id;

-- name: MarkDepsTried :exec
UPDATE deps_state SET tried_at = now() WHERE project_id = @project_id;

-- name: ListDepsStale :many
-- Proyectos sin calcular, atrasados respecto al índice de rutas o calculados con otra base de fallos; los archivados no. Primero
-- los que llevan más sin intentarse: uno que siempre falla pasa al final de la cola.
SELECT s.project_id FROM trunk_index_state s
JOIN projects p ON p.id = s.project_id AND p.jigd_doubt_ms IS NULL AND p.jigd_unlinked_name IS NULL AND p.archived_at IS NULL
LEFT JOIN deps_state d ON d.project_id = s.project_id
WHERE s.touch_tip > 0 AND (d.project_id IS NULL OR d.tx < s.touch_tip OR d.osv_sync <> @osv_sync::text)
ORDER BY d.tried_at ASC NULLS FIRST
LIMIT @lim::int;

-- name: ListDepsPaths :many
-- Las rutas vigentes del tronco, por tramos: quien llama se queda con los archivos de bloqueo.
SELECT path, tx FROM path_current
WHERE project_id = @project_id AND live AND path > @after::text
ORDER BY path
LIMIT @lim::int;

-- name: ListDepsFiles :many
SELECT * FROM deps_file WHERE project_id = @project_id ORDER BY path;

-- name: UpsertDepsFile :exec
INSERT INTO deps_file (project_id, path, ecosystem, tx, packages, edges, truncated, error, knows_direct, knows_dev)
VALUES (@project_id, @path, @ecosystem, @tx, @packages, @edges, @truncated, @error, @knows_direct, @knows_dev)
ON CONFLICT (project_id, path) DO UPDATE SET
    ecosystem = EXCLUDED.ecosystem, tx = EXCLUDED.tx, packages = EXCLUDED.packages, edges = EXCLUDED.edges, truncated = EXCLUDED.truncated, error = EXCLUDED.error,
    knows_direct = EXCLUDED.knows_direct, knows_dev = EXCLUDED.knows_dev;

-- name: DeleteDepsFile :exec
DELETE FROM deps_file WHERE project_id = @project_id AND path = @path;

-- name: ListDepsSince :many
SELECT ecosystem, name, version, since_tx FROM deps_package WHERE project_id = @project_id AND path = @path;

-- name: DeleteDepsPackages :exec
DELETE FROM deps_package WHERE project_id = @project_id AND path = @path;

-- name: InsertDepsPackages :exec
-- Los paquetes de un archivo, de una vez (rows es un arreglo json). No es COPY: la tabla tiene seguridad por filas.
INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, requires, since_tx, license)
SELECT @project_id::uuid, @path::text, r.ecosystem, r.name, r.version, r.direct, r.dev,
       ARRAY(SELECT jsonb_array_elements_text(r.requires)), r.since_tx, r.license
FROM jsonb_to_recordset(@rows::jsonb) AS r(ecosystem text, name text, version text, direct boolean, dev boolean, requires jsonb, since_tx bigint, license text);

-- name: ListDepsUsed :many
-- Cada versión usada una sola vez, con el primer @N en que se vio.
SELECT ecosystem, name, version, min(since_tx)::bigint AS since_tx FROM deps_package
WHERE project_id = @project_id
GROUP BY ecosystem, name, version
ORDER BY ecosystem, name, version;

-- name: ListDepsPackages :many
SELECT * FROM deps_package WHERE project_id = @project_id ORDER BY ecosystem, name, version, path;

-- name: ListDepsAlerts :many
-- Los abiertos primero: si el historial de resueltos pasa del tope, se queda fuera él.
SELECT a.*, coalesce(u.handle, '')::text AS dismissed_handle FROM deps_alert a
LEFT JOIN users u ON u.id = a.dismissed_by
WHERE a.project_id = @project_id
ORDER BY (a.resolved_at IS NOT NULL), a.first_tx DESC, a.id
LIMIT @lim::int;

-- name: GetDepsAlert :one
SELECT * FROM deps_alert WHERE project_id = @project_id AND id = @id;

-- name: UpsertDepsAlert :exec
-- Uno que se había cerrado y vuelve se reabre como nuevo; el descarte se conserva.
INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, aliases, summary, severity, fixed_in, url, first_tx)
VALUES (@project_id, @ecosystem, @name, @version, @vuln_id, @aliases, @summary, @severity, @fixed_in, @url, @first_tx)
ON CONFLICT (project_id, ecosystem, name, version, vuln_id) DO UPDATE SET
    aliases = EXCLUDED.aliases, summary = EXCLUDED.summary, severity = EXCLUDED.severity, fixed_in = EXCLUDED.fixed_in,
    url = EXCLUDED.url,
    first_tx = CASE WHEN deps_alert.resolved_at IS NULL THEN LEAST(deps_alert.first_tx, EXCLUDED.first_tx) ELSE EXCLUDED.first_tx END,
    first_seen_at = CASE WHEN deps_alert.resolved_at IS NULL THEN deps_alert.first_seen_at ELSE now() END,
    notified_at = CASE WHEN deps_alert.resolved_at IS NULL THEN deps_alert.notified_at ELSE NULL END,
    resolved_at = NULL;

-- name: ResolveDepsAlerts :exec
UPDATE deps_alert SET resolved_at = now() WHERE project_id = @project_id AND id = ANY(@ids::uuid[]) AND resolved_at IS NULL;

-- name: DeleteDepsAlerts :exec
-- Los abiertos que ya no caben en el tope. Los descartados no se borran: llevan un motivo escrito.
DELETE FROM deps_alert WHERE project_id = @project_id AND id = ANY(@ids::uuid[]) AND dismissed_at IS NULL;

-- name: DismissDepsAlert :execrows
UPDATE deps_alert SET dismissed_at = now(), dismissed_by = @dismissed_by, dismiss_reason = @dismiss_reason
WHERE project_id = @project_id AND id = @id AND dismissed_at IS NULL;

-- name: ReopenDepsAlert :execrows
UPDATE deps_alert SET dismissed_at = NULL, dismissed_by = NULL, dismiss_reason = ''
WHERE project_id = @project_id AND id = @id AND dismissed_at IS NOT NULL;

-- name: MarkDepsNotified :exec
UPDATE deps_alert SET notified_at = now() WHERE project_id = @project_id AND id = ANY(@ids::uuid[]);

-- name: PurgeDepsFiles :exec
DELETE FROM deps_file WHERE project_id = @project_id;

-- name: PurgeDepsAlerts :exec
DELETE FROM deps_alert WHERE project_id = @project_id;

-- name: PurgeDepsState :exec
DELETE FROM deps_state WHERE project_id = @project_id;
