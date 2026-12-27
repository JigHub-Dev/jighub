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

-- name: MergedProposalsOf :many
-- Las propuestas unidas tuyas y de tus agentes, las últimas primero: lo que Inicio enseña a quien no tiene cambios propios.
SELECT p.project_id, p.number, p.title, p.author_name, p.merged_at
FROM proposals p
WHERE p.author_id IN (SELECT u.id FROM users u WHERE u.id = sqlc.arg(user_id)::uuid OR u.responsible_user_id = sqlc.arg(user_id)::uuid)
  AND p.state = 'merged' AND p.project_id = ANY(sqlc.arg(projects)::uuid[])
ORDER BY p.merged_at DESC, p.number DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: TodayAnnouncements :many
-- Los anuncios de las organizaciones que sigues y de las que pediste aviso, publicados en la ventana: a quien le llega el aviso
-- (conv/anuncios.go). Sin los tuyos, los ocultos, los de un proyecto que silenciaste, los de un agente o una persona que
-- silenciaste ni los de una cuenta con la que hay un bloqueo (su responsable cuenta).
SELECT d.project_id, d.number, d.title, d.created_at
FROM follows f
JOIN org_discussions od ON od.org_id = f.followee_org_id
JOIN discussions d ON d.project_id = od.project_id AND NOT d.hidden
JOIN discussion_categories c ON c.id = d.category_id AND c.kind = 'anuncio'
JOIN projects p ON p.id = d.project_id AND p.discussions_on
WHERE f.follower_id = sqlc.arg(user_id)::uuid AND f.announcements
  AND d.project_id = ANY(sqlc.arg(projects)::uuid[])
  AND d.created_at > sqlc.arg(since)::timestamptz
  AND d.author_id IS DISTINCT FROM f.follower_id
  AND NOT EXISTS (SELECT 1 FROM project_subscriptions s
        WHERE s.project_id = d.project_id AND s.user_id = f.follower_id AND s.level = 'silencio')
  AND NOT EXISTS (SELECT 1 FROM users a LEFT JOIN users r ON r.id = a.responsible_user_id
        JOIN muted_agents m ON m.user_id = f.follower_id AND (m.agent = a.handle OR m.agent = r.handle)
        WHERE a.id = d.author_id)
  AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks b
        ON (b.blocker_id = f.follower_id AND (b.blocked_id = a.id OR b.blocked_id = a.responsible_user_id))
        OR (b.blocked_id = f.follower_id AND (b.blocker_id = a.id OR b.blocker_id = a.responsible_user_id))
        WHERE a.id = d.author_id)
ORDER BY d.created_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: SetDailySummary :exec
-- Enciende o apaga el correo de «Hoy» y dice si es semanal. Al encender se quita la baja que hubiera; al apagar, lo ya preparado no sale.
INSERT INTO notification_prefs (user_id, daily_summary, summary_weekly)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(enabled)::boolean, sqlc.arg(weekly)::boolean)
ON CONFLICT (user_id) DO UPDATE SET
    daily_summary = EXCLUDED.daily_summary,
    summary_weekly = EXCLUDED.summary_weekly,
    email_off_kinds = CASE WHEN EXCLUDED.daily_summary THEN array_remove(notification_prefs.email_off_kinds, 'hoy')
                           ELSE array_append(array_remove(notification_prefs.email_off_kinds, 'hoy'), 'hoy') END,
    updated_at = now();

-- name: ListDailySummaryUsers :many
-- Quienes lo encendieron con esa frecuencia, por tandas, con su hora y hasta qué día o semana lo tienen ya preparado. Si ya
-- toca lo decide notify.DaySchedule.Due, que es quien entiende las zonas horarias.
SELECT u.id, p.summary_hour, p.summary_timezone, p.summary_period FROM notification_prefs p
JOIN users u ON u.id = p.user_id
WHERE p.daily_summary AND p.summary_weekly = sqlc.arg(weekly)::boolean AND u.kind = 'person' AND u.disabled_at IS NULL
  AND u.id > sqlc.arg(after)::uuid
ORDER BY u.id
LIMIT sqlc.arg(tope)::int;

-- name: SetSummarySchedule :exec
-- A qué hora, en qué zona y de qué proyectos (ninguno: todos). No enciende ni apaga.
INSERT INTO notification_prefs (user_id, summary_hour, summary_timezone, summary_projects)
VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(hour)::smallint, sqlc.arg(timezone)::text, coalesce(sqlc.arg(projects)::uuid[], '{}'))
ON CONFLICT (user_id) DO UPDATE SET
    summary_hour = EXCLUDED.summary_hour,
    summary_timezone = EXCLUDED.summary_timezone,
    summary_projects = EXCLUDED.summary_projects,
    updated_at = now();

-- name: MarkSummaryPeriod :exec
-- El día o la semana para los que ya se preparó, hubiera algo o no.
UPDATE notification_prefs SET summary_period = sqlc.arg(period)::text WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: MarkSummarySent :exec
-- Hasta dónde llegó el último resumen que se preparó con algo que contar.
UPDATE notification_prefs SET summary_sent_at = sqlc.arg(at)::timestamptz WHERE user_id = sqlc.arg(user_id)::uuid;

-- name: WeeklyProposalReviews :many
-- Propuestas abiertas en las que te pidieron revisar y todavía no comentaste desde que te lo pidieron.
SELECT r.project_id, r.number, r.created_at FROM proposal_review_requests r
JOIN proposals p ON p.project_id = r.project_id AND p.number = r.number AND p.state = 'open'
WHERE r.user_id = sqlc.arg(user_id)::uuid AND r.project_id = ANY(sqlc.arg(projects)::uuid[])
  AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT r.number::text)
          AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > r.created_at)
ORDER BY r.created_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: WeeklyLandReviews :many
-- Cambios ya entrados en los que te pidieron revisar y siguen pendientes.
SELECT q.project_id, q.tx, q.created_at FROM review_requests q
WHERE q.requested_user_id = sqlc.arg(user_id)::uuid AND q.state = 'pending' AND q.project_id = ANY(sqlc.arg(projects)::uuid[])
ORDER BY q.created_at DESC
LIMIT sqlc.arg(max_rows)::int;
