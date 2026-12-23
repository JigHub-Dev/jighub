-- La página de un hito (internal/issues/pagina_de_hito.go, docs/diseno/HITOS.md). Todo va por project_id y milestone_id: un
-- hito es de un proyecto, y quien lee el proyecto lee todos sus issues.

-- Los números de una página: las abiertas en el orden puesto a mano (sin puesto, al final y por número); las cerradas, de la
-- más reciente a la más antigua.
-- name: MilestoneIssueNumbers :many
SELECT number FROM issues
WHERE project_id = $1 AND milestone_id = $2 AND state = $3
ORDER BY CASE WHEN state = 'open' THEN milestone_rank END NULLS LAST, closed_at DESC NULLS LAST, number
LIMIT sqlc.arg(max_rows) OFFSET sqlc.arg(skip_rows);

-- name: CountMilestoneIssues :many
SELECT state, count(*)::bigint AS n, COALESCE(sum(estimate), 0)::bigint AS points,
       count(*) FILTER (WHERE estimate IS NULL)::bigint AS unestimated
FROM issues WHERE project_id = $1 AND milestone_id = $2 GROUP BY state;

-- Cuántas issues de las que hoy tiene el hito se abrieron cada día (UTC).
-- name: MilestoneOpenedDays :many
SELECT to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day, count(*)::bigint AS n
FROM issues WHERE project_id = $1 AND milestone_id = $2
GROUP BY 1 ORDER BY 1;

-- Y cuántas de las hoy cerradas se cerraron cada día.
-- name: MilestoneClosedDays :many
SELECT to_char(closed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')::text AS day, count(*)::bigint AS n
FROM issues WHERE project_id = $1 AND milestone_id = $2 AND state = 'closed' AND closed_at IS NOT NULL
GROUP BY 1 ORDER BY 1;

-- Dos órdenes a la vez sobre el mismo hito van una detrás de otra. NO KEY: no estorba a quien pone o quita el hito de un issue.
-- name: LockMilestoneOrder :one
SELECT id FROM milestones WHERE project_id = $1 AND id = $2 FOR NO KEY UPDATE;

-- Guarda el orden entero de una vez. No toca updated_at: reordenar no es actividad del issue.
-- name: SaveMilestoneOrder :exec
UPDATE issues SET milestone_rank = array_position(sqlc.arg(numbers)::integer[], number)
WHERE project_id = $1 AND milestone_id = $2 AND number = ANY(sqlc.arg(numbers)::integer[]);
