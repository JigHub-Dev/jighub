-- Avisos en el teléfono (internal/push). Toda consulta que pide la web lleva la cuenta: cada quien ve y cambia solo lo suyo.

-- name: LockPushUser :exec
-- Ordena las altas y las bajas de una cuenta: el tope de dispositivos se cuenta dentro.
SELECT pg_advisory_xact_lock(hashtextextended('push:' || sqlc.arg(user_id)::text, 0));

-- name: EvictPushDevice :execrows
-- Al llegar al tope, el botón desaloja el dispositivo más antiguo sin sesión viva.
DELETE FROM push_devices WHERE push_devices.id = (
    SELECT d.id FROM push_devices d
    WHERE d.user_id = sqlc.arg(user_id)::uuid AND NOT EXISTS (SELECT 1 FROM sessions s
        WHERE s.token_hash = d.session_token_hash AND s.user_id = d.user_id
          AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days')
    ORDER BY d.created_at, d.id LIMIT 1);

-- name: GetPushDeviceByEndpoint :one
SELECT * FROM push_devices WHERE endpoint = $1 FOR UPDATE;

-- name: CountPushDevices :one
SELECT count(*) FROM push_devices WHERE user_id = $1;

-- name: InsertPushDevice :exec
INSERT INTO push_devices (user_id, session_token_hash, endpoint, p256dh, auth, name, tz)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: RebindPushDevice :exec
-- Volver a apuntar el mismo navegador, con la dirección que tenga ahora: cambia de sesión sin tocar sus preferencias ni lo ya
-- avisado.
UPDATE push_devices SET session_token_hash = sqlc.arg(session_token_hash), endpoint = sqlc.arg(endpoint), p256dh = sqlc.arg(p256dh),
    auth = sqlc.arg(auth), name = sqlc.arg(name), tz = sqlc.arg(tz), failures = 0, next_at = now()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: ListPushDevices :many
-- Todos los de la cuenta; «live» dice si tienen sesión viva y por tanto reciben.
SELECT sqlc.embed(d), (s.token_hash IS NOT NULL)::boolean AS live
FROM push_devices d
LEFT JOIN sessions s ON s.token_hash = d.session_token_hash AND s.user_id = d.user_id
    AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days'
WHERE d.user_id = $1
ORDER BY d.created_at, d.id;

-- name: GetPushDevice :one
SELECT d.* FROM push_devices d JOIN sessions s ON s.token_hash = d.session_token_hash AND s.user_id = d.user_id
WHERE d.id = sqlc.arg(id) AND d.user_id = sqlc.arg(user_id)
  AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days';

-- name: UpdatePushDevice :execrows
UPDATE push_devices SET broken = sqlc.arg(broken), review = sqlc.arg(review), mentions = sqlc.arg(mentions),
    questions = sqlc.arg(questions), agent_stuck = sqlc.arg(agent_stuck), swarm_stall = sqlc.arg(swarm_stall), limits = sqlc.arg(limits),
    agent_idle = sqlc.arg(agent_idle), queue_drained = sqlc.arg(queue_drained),
    show_text = sqlc.arg(show_text), quiet_from = sqlc.narg(quiet_from), quiet_to = sqlc.narg(quiet_to), next_at = now()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: RemovePushDevice :execrows
-- «Quitar».
DELETE FROM push_devices WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DropPushDevice :exec
-- El servicio de avisos ya no lo conoce, falla siempre, o su navegador pasó a otra cuenta.
-- Con la dirección: si mientras tanto el navegador cambió a otra, la fila sigue valiendo.
DELETE FROM push_devices WHERE id = sqlc.arg(id) AND endpoint = sqlc.arg(endpoint);

-- name: ListDuePushDevices :many
-- Los dispositivos a los que les toca y tienen algo sin avisar: sesión viva y cuenta sin desactivar. «cutoff» deja fuera los
-- últimos segundos, donde puede haber filas de transacciones sin confirmar con una hora anterior a la de otras ya visibles.
SELECT sqlc.embed(d), (now() - sqlc.arg(margin_seconds)::int * interval '1 second')::timestamptz AS cutoff
FROM push_devices d
JOIN sessions s ON s.token_hash = d.session_token_hash AND s.user_id = d.user_id
JOIN users u ON u.id = d.user_id
WHERE d.next_at <= now() AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
  AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days'
  AND (EXISTS (SELECT 1 FROM notifications n WHERE n.user_id = d.user_id AND n.state = 'nueva' AND n.updated_at > d.seen_until AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = n.project_id AND ((p.issues_off AND n.href ~ '^/[^/]+/[^/]+/(issues|hitos|preguntas|filtros)([/?#]|$)')
       OR (p.wiki_off AND n.href ~ '^/[^/]+/[^/]+/wiki([/?#]|$)') OR (NOT p.discussions_on AND n.href ~ '^/[^/]+/[^/]+/discusiones([/?#]|$)')))
                 AND n.updated_at <= now() - sqlc.arg(margin_seconds)::int * interval '1 second')
       OR EXISTS (SELECT 1 FROM conv_notices c WHERE c.recipient_user_id = d.user_id AND c.read_at IS NULL AND c.created_at > d.seen_until AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = c.project_id AND ((p.issues_off AND c.subject_kind = 'issue') OR (p.wiki_off AND c.subject_kind = 'wiki') OR (NOT p.discussions_on AND c.subject_kind = 'discussion')))
                 AND c.created_at <= now() - sqlc.arg(margin_seconds)::int * interval '1 second'))
ORDER BY d.next_at, d.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListPushNotices :many
-- Los avisos de jighub que van al teléfono, de los tipos `kinds` (internal/push) y, con only_org, solo de esa organización. Las propuestas, solo las que esperan a quien las recibe. Los bloqueos, el agente
-- silenciado y el texto de un comentario retirado, como en el correo (ListPendingEmail). El permiso de lectura lo comprueba
-- internal/push antes de enviar. Las preguntas, solo mientras esperan respuesta. Los topes y los presupuestos pueden no ser de
-- ningún proyecto: entonces project_id y org_id van a cero. Van por tandas, de lo más nuevo a lo más viejo: la siguiente empieza en
-- el último de esta (upto y before_id) y salta los proyectos de `hidden`, que ya se sabe que no lee.
SELECT n.id, n.updated_at, n.kind, n.title, n.href, COALESCE(p.id, '00000000-0000-0000-0000-000000000000')::uuid AS project_id,
       COALESCE(p.org_id, '00000000-0000-0000-0000-000000000000')::uuid AS org_id, COALESCE(p.slug, '')::text AS project_slug,
       COALESCE(o.slug, '')::text AS org_slug, COALESCE(n.detail->>'por', '')::text AS by_agent,
       COALESCE(q.blocked, false)::boolean AS blocked, COALESCE(q.fallback <> '', false)::boolean AS has_fallback, q.expires_at,
       (CASE WHEN EXISTS (SELECT 1 FROM (SELECT (CASE WHEN n.href ~ '#c-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN right(n.href, 36)::uuid END) AS cid OFFSET 0) k JOIN conv_comments c ON c.id = k.cid
             WHERE (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
                 OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)))
            THEN '' ELSE n.body END)::text AS body
FROM notifications n
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN organizations o ON o.id = p.org_id
LEFT JOIN agent_questions q ON n.kind = 'pregunta' AND q.project_id = n.project_id AND n.subject = 'pregunta ' || q.id::text
WHERE n.user_id = sqlc.arg(user_id) AND n.state = 'nueva' AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
  AND n.updated_at > sqlc.arg(since)::timestamptz AND (n.updated_at, n.id) < (sqlc.arg(upto)::timestamptz, sqlc.arg(before_id)::bigint)
  AND (n.project_id IS NULL OR n.project_id <> ALL(sqlc.arg(hidden)::uuid[]))
  AND n.updated_at > now() - interval '3 days'
  AND NOT COALESCE((p.issues_off AND n.href ~ '^/[^/]+/[^/]+/(issues|hitos|preguntas|filtros)([/?#]|$)')
       OR (p.wiki_off AND n.href ~ '^/[^/]+/[^/]+/wiki([/?#]|$)') OR (NOT p.discussions_on AND n.href ~ '^/[^/]+/[^/]+/discusiones([/?#]|$)'), false)
  AND n.kind = ANY(sqlc.arg(kinds)::text[])
  AND (n.kind <> 'analisis-grave' OR n.urgency = 'inmediata')
  AND (n.kind <> 'cola-agentes' OR n.subject = 'cola-sin-tareas')
  AND (sqlc.narg(only_org)::uuid IS NULL OR p.org_id = sqlc.narg(only_org)::uuid)
  AND (n.project_id IS NOT NULL OR n.kind IN ('tope-agente', 'presupuesto'))
  AND (n.kind <> 'pregunta' OR (q.state = 'waiting' AND q.expires_at > now()))
  AND (n.kind <> 'propuesta' OR n.detail->>'te_espera' = 'true')
  AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = p.org_id AND ob.user_id = n.user_id)
  AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub
        ON (ub.blocker_id = n.user_id AND ub.blocked_id = COALESCE(a.responsible_user_id, a.id))
        OR (ub.blocked_id = n.user_id AND ub.blocker_id = COALESCE(a.responsible_user_id, a.id))
      WHERE a.handle = COALESCE(NULLIF(n.detail->>'por', ''), (SELECT e.actor FROM events e WHERE e.id = n.event_id)))
  AND (n.kind IN ('mencion', 'aprobacion') OR NOT EXISTS (SELECT 1 FROM events e JOIN muted_agents m ON m.user_id = n.user_id AND (m.agent = e.actor OR m.agent IN
        (SELECT r.handle FROM users a JOIN users r ON r.id = a.responsible_user_id WHERE a.handle = e.actor))
      WHERE e.id = n.event_id))
ORDER BY n.updated_at DESC, n.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ListPushConvNotices :many
-- Menciones, pedidos de revisión y avisos a quien sigue de la conversación, de los tipos `kinds` y, con only_org, solo de esa organización, con los mismos bloqueos, silencio, cupo y extracto retirado que su correo
-- (ListPendingNoticeMail). Por tandas, como ListPushNotices.
SELECT n.id, n.created_at, n.kind, n.subject_kind, n.subject_key, n.comment_id, n.from_name, p.id AS project_id, p.org_id,
       p.slug AS project_slug, o.slug AS org_slug,
       (CASE WHEN n.stranger OR c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR h.comment_id IS NOT NULL
             OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)
             THEN '' ELSE n.excerpt END)::text AS excerpt
FROM conv_notices n
JOIN projects p ON p.id = n.project_id
JOIN organizations o ON o.id = p.org_id
LEFT JOIN conv_comments c ON c.id = n.comment_id
LEFT JOIN conv_moderation h ON h.comment_id = n.comment_id AND h.kind = 'hidden'
WHERE n.recipient_user_id = sqlc.arg(user_id)::uuid
  AND n.kind = ANY(sqlc.arg(kinds)::text[])
  AND (sqlc.narg(only_org)::uuid IS NULL OR p.org_id = sqlc.narg(only_org)::uuid)
  -- Como en el correo: lo de algo que sigue no sale si ya lo silenció o dejó de seguirlo.
  AND (left(n.kind, 7) <> 'follow_' OR EXISTS (SELECT 1 FROM conv_subscriptions f WHERE f.project_id = n.project_id
        AND f.subject_kind = n.subject_kind AND f.subject_key = n.subject_key AND f.user_id = n.recipient_user_id AND f.state = 'subscribed'))
  AND n.read_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
  AND NOT n.mail_capped
  AND NOT ((p.issues_off AND n.subject_kind = 'issue') OR (p.wiki_off AND n.subject_kind = 'wiki') OR (NOT p.discussions_on AND n.subject_kind = 'discussion'))
  AND n.created_at > sqlc.arg(since)::timestamptz AND (n.created_at, n.id) < (sqlc.arg(upto)::timestamptz, sqlc.arg(before_id)::uuid)
  AND n.project_id <> ALL(sqlc.arg(hidden)::uuid[])
  AND n.created_at > now() - interval '3 days'
  AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = p.org_id AND ob.user_id = n.recipient_user_id)
  AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub
        ON (ub.blocker_id = n.recipient_user_id AND ub.blocked_id = COALESCE(a.responsible_user_id, a.id))
        OR (ub.blocked_id = n.recipient_user_id AND ub.blocker_id = COALESCE(a.responsible_user_id, a.id))
      WHERE a.id = c.author_id OR (c.author_id IS NULL AND a.handle = n.from_name))
  AND (n.kind = 'mention' OR NOT EXISTS (SELECT 1 FROM project_subscriptions s
      WHERE s.user_id = n.recipient_user_id AND s.project_id = n.project_id AND s.level = 'silencio'))
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: PushDelivered :exec
UPDATE push_devices SET seen_until = sqlc.arg(seen_until), next_at = now() + sqlc.arg(wait_seconds)::int * interval '1 second', failures = 0
WHERE id = sqlc.arg(id);

-- name: PushNothing :exec
-- No había nada que enseñarle hasta el corte: no se vuelve a mirar.
UPDATE push_devices SET seen_until = sqlc.arg(seen_until) WHERE id = sqlc.arg(id);

-- name: PushPostpone :exec
UPDATE push_devices SET next_at = sqlc.arg(next_at) WHERE id = sqlc.arg(id);

-- name: PushFailed :exec
UPDATE push_devices SET failures = failures + 1, next_at = now() + sqlc.arg(wait_seconds)::int * interval '1 second'
WHERE id = sqlc.arg(id);
