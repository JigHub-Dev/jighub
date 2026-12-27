-- name: AddApiUsage :exec
-- Suma de una tanda lo contado en memoria (rows es un arreglo json, sin filas repetidas). org_id sale del titular. Lo de una
-- cuenta que ya no existe se descarta en vez de hacer fallar la tanda.
INSERT INTO api_usage (day, kind, subject_id, user_id, route, requests, errors, limited, org_id)
SELECT r.day, r.kind, r.subject_id, r.user_id, r.route, r.requests, r.errors, r.limited,
       CASE WHEN r.kind = 'app' THEN (SELECT a.owner_org_id FROM oauth_apps a WHERE a.id = r.subject_id)
            ELSE u.responsible_org_id END
FROM jsonb_to_recordset(@rows::jsonb) AS r(day date, kind text, subject_id uuid, user_id uuid, route text, requests bigint, errors bigint, limited bigint)
JOIN users u ON u.id = r.user_id
ON CONFLICT (kind, subject_id, user_id, day, route) DO UPDATE SET
    requests = api_usage.requests + EXCLUDED.requests,
    errors = api_usage.errors + EXCLUDED.errors,
    limited = api_usage.limited + EXCLUDED.limited;

-- name: PurgeApiUsage :execrows
DELETE FROM api_usage WHERE day < @before::date;

-- name: ApiUsageTotalsByUser :many
-- Lo de una cuenta (persona o agente): cada token suyo y cada aplicación que autorizó.
SELECT kind, subject_id, sum(requests)::bigint AS requests, sum(errors)::bigint AS errors, sum(limited)::bigint AS limited
FROM api_usage
WHERE user_id = @user_id AND day >= @since::date
GROUP BY kind, subject_id
ORDER BY sum(requests) DESC, kind, subject_id
LIMIT @max_rows;

-- name: ApiUsageRoutesByUser :many
-- Las rutas más usadas de cada uno de los de arriba.
SELECT kind, subject_id, route, requests, errors, limited FROM (
    SELECT kind, subject_id, route, sum(requests)::bigint AS requests, sum(errors)::bigint AS errors, sum(limited)::bigint AS limited,
           row_number() OVER (PARTITION BY kind, subject_id ORDER BY sum(requests) DESC, route) AS pos
    FROM api_usage
    WHERE user_id = @user_id AND day >= @since::date
    GROUP BY kind, subject_id, route
) t
WHERE pos <= @top::bigint
ORDER BY kind, subject_id, pos;

-- name: ApiUsageOfApp :one
-- El total de una aplicación entre todas las personas: cuántas, nunca quiénes.
SELECT coalesce(sum(requests), 0)::bigint AS requests, coalesce(sum(errors), 0)::bigint AS errors,
       coalesce(sum(limited), 0)::bigint AS limited, count(DISTINCT user_id)::bigint AS users
FROM api_usage
WHERE kind = 'app' AND subject_id = @app_id AND day >= @since::date;

-- name: ApiUsageRoutesOfApp :many
SELECT route, sum(requests)::bigint AS requests, sum(errors)::bigint AS errors, sum(limited)::bigint AS limited
FROM api_usage
WHERE kind = 'app' AND subject_id = @app_id AND day >= @since::date
GROUP BY route
ORDER BY sum(requests) DESC, route
LIMIT @max_rows;

-- name: ApiUsageTokenNames :many
SELECT id, name, revoked_at, expires_at FROM api_tokens WHERE id = ANY(@ids::uuid[]);

-- name: ApiUsageAppNames :many
SELECT id, name, client_id FROM oauth_apps WHERE id = ANY(@ids::uuid[]);

-- name: ApiUsageLimited :many
-- Las cuentas a las que la API o MCP contestó 429, de más a menos: solo para la administración de la instalación.
SELECT u.handle, sum(a.limited)::bigint AS limited, max(a.day)::date AS last_day
FROM api_usage a JOIN users u ON u.id = a.user_id
WHERE a.limited > 0 AND a.day >= @since::date
GROUP BY u.id, u.handle
ORDER BY sum(a.limited) DESC, u.handle
LIMIT @max_rows;
