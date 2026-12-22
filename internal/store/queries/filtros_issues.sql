-- Filtros guardados de issues y sus avisos (internal/issues/filtros.go, internal/jobs/filtros.go).

-- Los compartidos del proyecto y los de quien mira (sin sesión, user_id es el uuid cero: solo los compartidos).
-- name: ListIssueFilters :many
SELECT f.id, f.project_id, f.owner_id, f.name, f.search, f.pinned, f.created_at, f.updated_at,
       (a.user_id IS NOT NULL)::boolean AS alert, COALESCE(a.too_broad, false)::boolean AS too_broad
FROM issue_filters f
LEFT JOIN issue_filter_alerts a ON a.filter_id = f.id AND a.user_id = sqlc.arg(user_id)::uuid
WHERE f.project_id = sqlc.arg(project_id)::uuid AND (f.owner_id IS NULL OR f.owner_id = sqlc.arg(user_id)::uuid)
ORDER BY (f.owner_id IS NOT NULL), lower(f.name), f.id;

-- name: GetIssueFilter :one
SELECT f.id, f.project_id, f.owner_id, f.name, f.search, f.pinned, f.created_at, f.updated_at,
       (a.user_id IS NOT NULL)::boolean AS alert, COALESCE(a.too_broad, false)::boolean AS too_broad
FROM issue_filters f
LEFT JOIN issue_filter_alerts a ON a.filter_id = f.id AND a.user_id = sqlc.arg(user_id)::uuid
WHERE f.project_id = sqlc.arg(project_id)::uuid AND f.id = sqlc.arg(id)::uuid
  AND (f.owner_id IS NULL OR f.owner_id = sqlc.arg(user_id)::uuid);

-- Sin fila devuelta, se llegó al tope (max_total) de esa lista: la compartida o la de esa persona.
-- name: CreateIssueFilter :one
INSERT INTO issue_filters (project_id, owner_id, name, search, pinned, created_by)
SELECT sqlc.arg(project_id)::uuid, sqlc.narg(owner_id)::uuid, sqlc.arg(name)::text, sqlc.arg(search)::text, sqlc.arg(pinned)::boolean, sqlc.arg(created_by)::uuid
WHERE (SELECT count(*) FROM issue_filters f WHERE f.project_id = sqlc.arg(project_id)::uuid AND f.owner_id IS NOT DISTINCT FROM sqlc.narg(owner_id)::uuid) < sqlc.arg(max_total)::int
RETURNING id;

-- name: UpdateIssueFilter :execrows
UPDATE issue_filters SET name = sqlc.arg(name)::text, search = sqlc.arg(search)::text, pinned = sqlc.arg(pinned)::boolean, updated_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id)::uuid;

-- name: DeleteIssueFilter :execrows
DELETE FROM issue_filters WHERE project_id = sqlc.arg(project_id)::uuid AND id = sqlc.arg(id)::uuid;

-- name: CountIssueFilterAlerts :one
SELECT count(*) FROM issue_filter_alerts WHERE user_id = sqlc.arg(user_id)::uuid AND project_id = sqlc.arg(project_id)::uuid;

-- name: CreateIssueFilterAlert :exec
INSERT INTO issue_filter_alerts (filter_id, project_id, user_id, seen)
VALUES (sqlc.arg(filter_id)::uuid, sqlc.arg(project_id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(seen)::integer[])
ON CONFLICT (filter_id, user_id) DO NOTHING;

-- name: DeleteIssueFilterAlert :exec
DELETE FROM issue_filter_alerts WHERE filter_id = sqlc.arg(filter_id)::uuid AND user_id = sqlc.arg(user_id)::uuid;

-- La búsqueda cambió: lo que ya la cumpla se anota sin avisar en la pasada siguiente.
-- name: ResetIssueFilterAlerts :exec
UPDATE issue_filter_alerts SET seen = '{}', ready = false, too_broad = false, checked_at = created_at, round = round + 1
WHERE filter_id = sqlc.arg(filter_id)::uuid;

-- Los que llevan más sin revisarse, de todas las organizaciones (corre en mantenimiento).
-- Como mucho per_user de cada cuenta, para que una con avisos en muchos proyectos no atrase a las demás.
-- name: ListIssueFilterAlertsDue :many
SELECT d.filter_id, d.user_id, d.seen, d.ready, d.too_broad, d.round, d.created_at, d.notified_at, d.project_id, d.name, d.search
FROM (
    SELECT a.filter_id, a.user_id, a.seen, a.ready, a.too_broad, a.round, a.created_at, a.notified_at, a.checked_at, f.project_id, f.name, f.search,
           row_number() OVER (PARTITION BY a.user_id ORDER BY a.checked_at, a.filter_id) AS turn
    FROM issue_filter_alerts a
    JOIN issue_filters f ON f.id = a.filter_id AND (f.owner_id IS NULL OR f.owner_id = a.user_id)
    WHERE a.checked_at <= sqlc.arg(before)::timestamptz
) d
WHERE d.turn <= sqlc.arg(per_user)::int
ORDER BY d.checked_at, d.filter_id, d.user_id
LIMIT sqlc.arg(max_rows);

-- No guarda nada si la ronda cambió mientras se revisaba: la búsqueda es otra y el reinicio manda.
-- name: SaveIssueFilterAlert :exec
UPDATE issue_filter_alerts SET seen = sqlc.arg(seen)::integer[], ready = sqlc.arg(ready)::boolean, too_broad = sqlc.arg(too_broad)::boolean,
       round = sqlc.arg(round)::integer, checked_at = sqlc.arg(checked_at)::timestamptz, notified_at = sqlc.narg(notified_at)::timestamptz
WHERE filter_id = sqlc.arg(filter_id)::uuid AND user_id = sqlc.arg(user_id)::uuid AND round = sqlc.arg(was_round)::integer;

-- name: TouchIssueFilterAlert :exec
UPDATE issue_filter_alerts SET checked_at = sqlc.arg(checked_at)::timestamptz
WHERE filter_id = sqlc.arg(filter_id)::uuid AND user_id = sqlc.arg(user_id)::uuid;
