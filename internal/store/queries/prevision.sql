-- La previsión del enjambre (internal/prevision, docs/diseno/PREVISION-DEL-ENJAMBRE.md): a qué hora se acaba el trabajo de la
-- cola o el presupuesto. Quien llama ya comprobó que quien lee es miembro. Todo va por proyecto y con índice.

-- name: ForecastQueuePending :one
-- Lo que queda en la cola: lo que el enjambre puede terminar (tomado, o libre sin esperar a una persona) y lo que espera a
-- una. Lo que ya entró y espera @verde no cuenta en ninguno: su trabajo está hecho.
SELECT count(*) FILTER (WHERE q.holder <> '' OR (NOT q.changed AND q.tries < sqlc.arg(max_tries)::int))::int AS pending,
    count(*) FILTER (WHERE q.holder = '' AND (q.changed OR q.tries >= sqlc.arg(max_tries)::int))::int AS for_person
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id)::uuid AND i.state = 'open'
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending');

-- name: ForecastQueueDone :one
-- Las tomas terminadas desde `since`: cuántas, desde cuándo se trabajaba en ellas y cuándo fue la última.
SELECT count(*)::int AS done, min(COALESCE(taken_at, done_at))::timestamptz AS started, max(done_at)::timestamptz AS latest
FROM issue_queue_done
WHERE project_id = sqlc.arg(project_id)::uuid AND done_at >= sqlc.arg(since)::timestamptz;

-- name: ForecastQueueLanded :one
-- Lo mismo para lo que ya entró desde `since` y sigue en la cola esperando @verde: todavía no está en las terminadas.
SELECT count(DISTINCT q.issue_id)::int AS done, min(COALESCE(q.taken_at, l.created_at))::timestamptz AS started,
    max(l.created_at)::timestamptz AS latest
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
JOIN issue_land_links l ON l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending'
WHERE q.project_id = sqlc.arg(project_id)::uuid AND i.state = 'open' AND l.created_at >= sqlc.arg(since)::timestamptz;

-- name: ForecastSpend :many
-- El gasto declarado desde `since`, por cuenta y momento de envío (un envío entero lleva la misma hora). Los días acotan:
-- cargar historia vieja no es gasto de ahora.
SELECT account_id, updated_at AS sent_at, sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens)::bigint AS tokens
FROM agent_token_usage
WHERE project_id = sqlc.arg(project_id)::uuid AND day >= sqlc.arg(since_day)::date AND day <= sqlc.arg(until_day)::date
  AND updated_at >= sqlc.arg(since)::timestamptz
GROUP BY account_id, updated_at
ORDER BY updated_at DESC, account_id
LIMIT sqlc.arg(max_rows)::int;
