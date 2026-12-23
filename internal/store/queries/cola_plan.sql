-- Planes con el reparto en pausa (migración 20261237000000_plan_en_pausa.sql, internal/issues/cola_plan.go). La fila cuenta
-- solo mientras su issue siga en el proyecto en que se pausó.

-- name: PlanPauseSet :execrows
-- Ya pausado no cambia: se queda quién y desde cuándo.
INSERT INTO issue_plan_pauses (issue_id, project_id, paused_at, paused_by, reason)
VALUES (sqlc.arg(issue_id), sqlc.arg(project_id), sqlc.arg(now)::timestamptz, sqlc.arg(by_user)::uuid, sqlc.arg(reason)::text)
ON CONFLICT (issue_id) DO UPDATE SET project_id = EXCLUDED.project_id, paused_at = EXCLUDED.paused_at, paused_by = EXCLUDED.paused_by,
    reason = EXCLUDED.reason
WHERE issue_plan_pauses.project_id <> EXCLUDED.project_id;

-- name: PlanPauseClear :execrows
DELETE FROM issue_plan_pauses WHERE issue_id = sqlc.arg(issue_id) AND project_id = sqlc.arg(project_id);

-- name: PlanPauses :many
SELECT i.number, x.paused_at, x.reason, COALESCE(u.handle::text, '')::text AS paused_handle
FROM issue_plan_pauses x
JOIN issues i ON i.id = x.issue_id AND i.project_id = x.project_id
LEFT JOIN users u ON u.id = x.paused_by
WHERE x.project_id = sqlc.arg(project_id)
ORDER BY i.number;

-- name: PlanPaused :many
-- Cada issue del proyecto que alguna pausa alcanza, con el número del issue pausado más cercano (él mismo u otro más arriba).
WITH RECURSIVE under AS (
    SELECT x.issue_id AS id, x.issue_id AS plan, 0 AS depth FROM issue_plan_pauses x WHERE x.project_id = sqlc.arg(project_id)
    UNION ALL
    SELECT c.child_id, u.plan, u.depth + 1 FROM under u JOIN issue_parents c ON c.parent_id = u.id WHERE u.depth < sqlc.arg(max_depth)::int
)
SELECT DISTINCT ON (i.number) i.number, r.number AS plan
FROM under u
JOIN issues i ON i.id = u.id AND i.project_id = sqlc.arg(project_id)
JOIN issues r ON r.id = u.plan AND r.project_id = sqlc.arg(project_id)
ORDER BY i.number, u.depth;
