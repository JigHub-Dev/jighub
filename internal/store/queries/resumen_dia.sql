-- Resumen del día (internal/hoy, docs/diseno/RESUMEN-DEL-DIA.md). `projects` son los que quien lee puede ver ahora. Cada
-- consulta lee como mucho un número fijo de filas, tenga la historia que tenga. «Tuyo» es lo de tu cuenta y lo de los
-- agentes a tu cargo, según change_authors (nunca por el nombre que declara jig).

-- name: TodayChanges :many
-- Los últimos `tope` land de la ventana, de quien sea; `mine` marca los tuyos. Si salen `tope` filas, hay más sin mirar.
SELECT t.project_id, t.tx, split_part(t.agent, '/', 1)::text AS agent,
    COALESCE((SELECT a.author_id IN (SELECT u.id FROM users u WHERE u.id = sqlc.arg(user_id)::uuid OR u.responsible_user_id = sqlc.arg(user_id)::uuid)
              FROM change_authors a WHERE a.project_id = t.project_id AND a.tx = t.tx), false)::boolean AS mine
FROM (
    SELECT i.project_id, i.tx, i.agent FROM trunk_index i
    WHERE i.project_id = ANY(sqlc.arg(projects)::uuid[]) AND i.landed_at >= sqlc.arg(since)::timestamptz AND i.kind = 'land'
    ORDER BY i.landed_at DESC LIMIT sqlc.arg(tope)::int
) t;

-- name: TodayReverts :many
-- Reversiones de la ventana que deshicieron un cambio tuyo, de cuando sea.
SELECT r.project_id, r.tx, o.tx AS of_tx, split_part(o.agent, '/', 1)::text AS agent, r.landed_at
FROM (
    SELECT i.project_id, i.tx, i.of_tx, i.landed_at FROM trunk_index i
    WHERE i.project_id = ANY(sqlc.arg(projects)::uuid[]) AND i.landed_at >= sqlc.arg(since)::timestamptz AND i.kind = 'revert' AND i.of_tx IS NOT NULL
    ORDER BY i.landed_at DESC LIMIT sqlc.arg(tope)::int
) r
JOIN trunk_index o ON o.project_id = r.project_id AND o.tx = r.of_tx
WHERE EXISTS (SELECT 1 FROM change_authors a
              WHERE a.project_id = o.project_id AND a.tx = o.tx
                AND a.author_id IN (SELECT u.id FROM users u WHERE u.id = sqlc.arg(user_id)::uuid OR u.responsible_user_id = sqlc.arg(user_id)::uuid))
ORDER BY r.landed_at DESC;

-- name: TodayQuestions :many
-- Preguntas sin responder de tus agentes y de los de las organizaciones que son tuyas. Que sigas siendo miembro del proyecto
-- lo comprueba quien llama.
SELECT q.id, q.project_id, q.agent, q.question, q.blocked, q.created_at
FROM agent_questions q
WHERE q.project_id = ANY(sqlc.arg(projects)::uuid[]) AND q.state = 'waiting' AND q.expires_at > sqlc.arg(now)::timestamptz
  AND (q.owner = sqlc.arg(user_id)::uuid
       OR q.owner IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner'))
ORDER BY q.blocked DESC, q.created_at
LIMIT sqlc.arg(max_rows)::int;

-- name: TodayProposals :many
-- Propuestas abiertas tuyas y de tus agentes.
SELECT p.project_id, p.number, p.title, p.author_name, p.updated_at
FROM proposals p
WHERE p.author_id IN (SELECT u.id FROM users u WHERE u.id = sqlc.arg(user_id)::uuid OR u.responsible_user_id = sqlc.arg(user_id)::uuid)
  AND p.state = 'open' AND p.project_id = ANY(sqlc.arg(projects)::uuid[])
ORDER BY p.updated_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: SetDailySummary :exec
-- Enciende o apaga el correo diario. Al encender se quita la baja que hubiera; al apagar, lo ya preparado no sale.
INSERT INTO notification_prefs (user_id, daily_summary) VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(enabled)::boolean)
ON CONFLICT (user_id) DO UPDATE SET
    daily_summary = EXCLUDED.daily_summary,
    email_off_kinds = CASE WHEN EXCLUDED.daily_summary THEN array_remove(notification_prefs.email_off_kinds, 'hoy')
                           ELSE array_append(array_remove(notification_prefs.email_off_kinds, 'hoy'), 'hoy') END,
    updated_at = now();

-- name: ListDailySummaryUsers :many
-- Quienes lo encendieron y todavía no lo tienen preparado para `day` (AAAA-MM-DD): la clave es la de notify.DayDigestKey.
SELECT u.id FROM notification_prefs p
JOIN users u ON u.id = p.user_id
WHERE p.daily_summary AND u.kind = 'person' AND u.disabled_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key = 'hoy:' || u.id::text || ':' || sqlc.arg(day)::text)
ORDER BY u.id
LIMIT sqlc.arg(tope)::int;
