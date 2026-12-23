-- Tráfico de los proyectos (internal/trafico). Solo cifras: de quién visitó no se guarda nada.

-- name: AddTrafficDay :exec
-- Suma a lo que ya haya: varios procesos vuelcan el mismo día. Un proyecto borrado entre la visita y el volcado no inserta nada.
INSERT INTO traffic_days (project_id, day, views, visitors)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(day)::date, sqlc.arg(views)::bigint, sqlc.arg(visitors)::bigint
WHERE EXISTS (SELECT 1 FROM projects WHERE id = sqlc.arg(project_id)::uuid)
ON CONFLICT (project_id, day) DO UPDATE SET views = traffic_days.views + excluded.views, visitors = traffic_days.visitors + excluded.visitors;

-- name: AddTrafficItem :exec
-- Un nombre nuevo que pasa del tope del proyecto y día se suma a «otras» (nombre vacío).
INSERT INTO traffic_items (project_id, day, kind, name, views)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(day)::date, sqlc.arg(kind)::text,
    CASE WHEN EXISTS (SELECT 1 FROM traffic_items t WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.day = sqlc.arg(day)::date
                      AND t.kind = sqlc.arg(kind)::text AND t.name = sqlc.arg(name)::text)
           OR (SELECT count(*) FROM traffic_items t WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.day = sqlc.arg(day)::date
               AND t.kind = sqlc.arg(kind)::text AND t.name <> '') < sqlc.arg(max_names)::bigint
         THEN sqlc.arg(name)::text ELSE '' END,
    sqlc.arg(views)::bigint
WHERE EXISTS (SELECT 1 FROM projects WHERE id = sqlc.arg(project_id)::uuid)
ON CONFLICT (project_id, day, kind, name) DO UPDATE SET views = traffic_items.views + excluded.views;

-- name: ListTrafficDays :many
SELECT day, views, visitors FROM traffic_days
WHERE project_id = sqlc.arg(project_id) AND day >= sqlc.arg(since)::date
ORDER BY day;

-- name: SumTrafficItems :many
-- Los nombres de un tipo en el tramo, de más a menos. Las filas están acotadas por el tope diario.
SELECT name, sum(views)::bigint AS views FROM traffic_items
WHERE project_id = sqlc.arg(project_id) AND kind = sqlc.arg(kind) AND day >= sqlc.arg(since)::date
GROUP BY name
ORDER BY 2 DESC, name;

-- name: PurgeTrafficDays :exec
DELETE FROM traffic_days WHERE day < sqlc.arg(before)::date;

-- name: PurgeTrafficItems :exec
DELETE FROM traffic_items WHERE day < sqlc.arg(before)::date;

-- name: DeleteTrafficReferrers :exec
-- Al traspasar un proyecto, de dónde llegaban las visitas no pasa a la nueva dueña.
DELETE FROM traffic_items WHERE project_id = sqlc.arg(project_id) AND kind = 'referrer';
