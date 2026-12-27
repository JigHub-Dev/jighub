-- name: InsertHubEvent :one
INSERT INTO events (project_id, kind, tx, actor, task, subject, title, body, data, dedupe_key)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (dedupe_key) DO NOTHING
RETURNING *;

-- El replay de la web en vivo. Las clases de `skip_kinds` no se anuncian, y por eso tampoco gastan el tope de la tanda.
-- name: ListEventsAfter :many
SELECT * FROM events e
WHERE project_id = sqlc.narg(project_id) AND id > sqlc.arg(after_id)::bigint AND NOT (kind = ANY(sqlc.arg(skip_kinds)::text[]))
  AND jighub_asunto_abierto(e.project_id, CASE WHEN e.kind LIKE 'issue.%' OR e.kind LIKE 'milestone.%' THEN 'issue'
      WHEN e.kind LIKE 'wiki.%' THEN 'wiki' ELSE e.data->'subject'->>'kind' END)
ORDER BY id LIMIT sqlc.arg(max_rows);

-- La fuente de GET …/events. Solo las clases que se publican (así una página no sale vacía habiendo más) y nada que quien
-- llama no pueda leer ahora: comentarios borrados u ocultos por moderación, y lo de una discusión oculta o de un proyecto con
-- las discusiones apagadas. El permiso sobre el proyecto lo decide quien llama. El orden de los ids dentro de un proyecto es el
-- de confirmación (disparador events_en_orden), así que seguir desde el último id no salta nada.
-- name: ListFeedEvents :many
SELECT e.* FROM events e
WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.id > sqlc.arg(after_id)::bigint AND e.kind = ANY(sqlc.arg(kinds)::text[])
  AND (e.kind = 'comment.deleted' OR NOT EXISTS (SELECT 1 FROM (SELECT (CASE WHEN e.data->>'comment_id' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN (e.data->>'comment_id')::uuid END) AS cid OFFSET 0) k JOIN conv_comments c ON c.id = k.cid
                  WHERE (c.deleted_at IS NOT NULL OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))))
  AND (e.data->'subject'->>'kind' IS DISTINCT FROM 'discussion'
       OR EXISTS (SELECT 1 FROM discussions d JOIN projects p ON p.id = d.project_id
                  WHERE d.project_id = e.project_id AND d.number::text = e.data->'subject'->>'key' AND NOT d.hidden AND p.discussions_on))
  AND jighub_asunto_abierto(e.project_id, CASE WHEN e.kind LIKE 'issue.%' OR e.kind LIKE 'milestone.%' THEN 'issue'
      WHEN e.kind LIKE 'wiki.%' THEN 'wiki' ELSE e.data->'subject'->>'kind' END)
ORDER BY e.id
LIMIT sqlc.arg(max_rows);

-- name: LastEventTx :one
SELECT COALESCE(max(tx), 0)::bigint FROM events WHERE project_id = $1 AND kind = $2;

-- name: MaxEventID :one
SELECT COALESCE(max(id), 0)::bigint FROM events WHERE project_id = $1;

-- name: ListOrgMemberIDs :many
SELECT m.user_id, m.role FROM org_members m WHERE m.org_id = $1 ORDER BY m.created_at;

-- name: GetUserByHandleLower :one
SELECT * FROM users WHERE handle = lower($1);

-- name: GetSubscriptionLevel :one
SELECT level FROM project_subscriptions WHERE user_id = $1 AND project_id = $2;

-- name: ListSubscriptions :many
SELECT * FROM project_subscriptions WHERE project_id = $1;

-- name: SetSubscription :exec
INSERT INTO project_subscriptions (user_id, project_id, level) VALUES ($1, $2, $3)
ON CONFLICT (user_id, project_id) DO UPDATE SET level = EXCLUDED.level, updated_at = now();

-- name: IsAgentMuted :one
SELECT EXISTS (SELECT 1 FROM muted_agents m WHERE m.user_id = $1 AND (m.agent = $2 OR m.agent IN
    (SELECT r.handle FROM users a JOIN users r ON r.id = a.responsible_user_id WHERE a.handle = $2)));

-- name: MuteAgent :exec
INSERT INTO muted_agents (user_id, agent) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnmuteAgent :exec
DELETE FROM muted_agents WHERE user_id = $1 AND agent = $2;

-- name: GetPrefs :one
SELECT * FROM notification_prefs WHERE user_id = $1;

-- name: UpsertPrefs :exec
INSERT INTO notification_prefs (user_id, email, email_immediate, digest, email_off_kinds) VALUES ($1, $2, $3, $4, COALESCE(sqlc.arg(email_off_kinds)::text[], '{}'))
ON CONFLICT (user_id) DO UPDATE SET email = EXCLUDED.email, email_immediate = EXCLUDED.email_immediate, digest = EXCLUDED.digest,
    email_off_kinds = EXCLUDED.email_off_kinds, updated_at = now();

-- name: InsertNotification :one
INSERT INTO notifications (user_id, project_id, event_id, kind, urgency, subject, title, body, href, tx, detail)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: BumpRecentNotification :one
-- Suma un aviso a uno abierto del mismo tipo y asunto de la última hora (sin crear otro): lo deja como nuevo y con el texto más reciente.
-- A un veredicto («pide cambios», visto bueno) no se le suma nada: un comentario posterior lo taparía.
UPDATE notifications SET count = count + 1, event_id = $5, title = $6, body = $7, href = $8, detail = $9, updated_at = now(),
    state = CASE WHEN state = 'vista' THEN 'nueva' ELSE state END, emailed_at = NULL
WHERE id = (SELECT n.id FROM notifications n
            WHERE n.user_id = $1 AND n.project_id = $2 AND n.kind = $3 AND n.subject = $4 AND n.group_key = '' AND n.state <> 'hecha'
              AND n.updated_at > now() - interval '1 hour' AND n.detail->>'veredicto' IS NULL
            ORDER BY n.updated_at DESC LIMIT 1)
RETURNING id;

-- name: UpsertDigest :one
INSERT INTO notifications (user_id, project_id, event_id, kind, urgency, group_key, title, body, href, tx, count, detail)
VALUES ($1, $2, $3, 'resumen-tarea', 'resumen', $4, $5, $6, $7, $8, 1, $9)
ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha' DO UPDATE SET
    count = notifications.count + 1, title = EXCLUDED.title, body = EXCLUDED.body, href = EXCLUDED.href, tx = EXCLUDED.tx,
    detail = EXCLUDED.detail, updated_at = now(), state = CASE WHEN notifications.state = 'vista' THEN 'nueva' ELSE notifications.state END,
    emailed_at = NULL
RETURNING *;

-- name: UpsertIssueDigest :one
-- El resumen del día de issues nuevas para quien mantiene: una fila abierta por persona, proyecto y día.
INSERT INTO notifications (user_id, project_id, event_id, kind, urgency, group_key, title, body, href, count, detail)
VALUES ($1, $2, $3, 'issue-abierto', 'resumen', $4, $5, '', $6, 1, $7)
ON CONFLICT (user_id, group_key) WHERE group_key <> '' AND state <> 'hecha' DO UPDATE SET
    count = notifications.count + 1, event_id = EXCLUDED.event_id, title = EXCLUDED.title, href = EXCLUDED.href,
    detail = EXCLUDED.detail, updated_at = now(), state = CASE WHEN notifications.state = 'vista' THEN 'nueva' ELSE notifications.state END,
    emailed_at = NULL
RETURNING *;

-- name: GetOpenDigest :one
SELECT * FROM notifications WHERE user_id = $1 AND group_key = $2 AND state <> 'hecha';

-- El extracto de un comentario borrado, oculto o editado después del aviso (el enlace acaba en «#c-<id>») no se pinta: se
-- comprueba al leer.
-- name: ListInbox :many
SELECT n.id, n.user_id, n.project_id, n.event_id, n.kind, n.urgency, n.group_key, n.subject, n.title,
       (CASE WHEN EXISTS (SELECT 1 FROM (SELECT (CASE WHEN n.href ~ '#c-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN right(n.href, 36)::uuid END) AS cid OFFSET 0) k JOIN conv_comments c ON c.id = k.cid
                          WHERE (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
                                 OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)))
             THEN '' ELSE n.body END)::text AS body,
       n.href, n.tx, n.count, n.detail, n.state, n.created_at, n.updated_at, n.seen_at, n.done_at, n.emailed_at, n.snoozed_until, n.saved_at, p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug FROM notifications n
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN organizations o ON o.id = p.org_id
-- La condición y el orden son los de notifications_inbox_idx (`<=` entre booleanos: sin las hechas, solo las falsas): así un
-- LIMIT lee lo que devuelve en vez de ordenar todos los avisos de la persona.
WHERE n.user_id = sqlc.arg(user_id) AND (n.state = 'hecha') <= sqlc.arg(incluir_hechas)::boolean
  AND jighub_enlace_abierto(n.project_id, n.href) -- lo de una sección apagada vuelve al encenderla
ORDER BY (n.state = 'hecha'), n.updated_at DESC
LIMIT sqlc.arg(max_filas);

-- name: ListClosableNotifications :many
-- Lo que «marcar todo como hecho» puede cerrar: ni hecho, ni guardado, ni pospuesto, ni un resumen.
SELECT n.id, n.project_id, n.kind, n.detail, p.slug AS project_slug, o.slug AS org_slug FROM notifications n
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN organizations o ON o.id = p.org_id
WHERE n.user_id = sqlc.arg(user_id) AND (n.state = 'hecha') <= false
  AND jighub_enlace_abierto(n.project_id, n.href)
  AND n.saved_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
  AND n.kind NOT IN ('resumen-tarea', 'digest-seguidos', 'resumen-dia')
ORDER BY (n.state = 'hecha'), n.updated_at DESC
LIMIT sqlc.arg(max_filas);

-- name: GetNotification :one
SELECT n.*, p.slug AS project_slug, p.name AS project_name FROM notifications n
LEFT JOIN projects p ON p.id = n.project_id
WHERE n.id = $1 AND n.user_id = $2;

-- name: PendingForBadge :many
-- Los avisos de la bandeja sin ver más los de la conversación sin leer, por proyecto (NULL: de la cuenta), para el contador de la
-- cabecera: quien llama suma solo lo de proyectos que la persona lee. Mira como mucho `tope` filas de cada fuente
-- (`de_conv`): si una fuente llega al tope, hay más de lo que sale aquí. Los avisos de la conversación repiten la condición de
-- jighub_asunto_abierto en vez de llamarla: la función no se integra en el plan y corre una vez por fila, en cada página.
-- `silenced` dice si el proyecto está en «Silenciado» (internal/callado), para no pedirlo aparte en cada página.
SELECT t.project_id, t.kind::text AS kind, t.de_conv::boolean AS de_conv, count(*) AS total,
    (EXISTS (SELECT 1 FROM project_subscriptions s WHERE s.user_id = sqlc.arg(user_id)::uuid AND s.project_id = t.project_id AND s.level = 'silencio'))::boolean AS silenced
FROM (
    (SELECT n.project_id, n.kind, false AS de_conv FROM notifications n
     WHERE n.user_id = sqlc.arg(user_id)::uuid AND n.state = 'nueva' AND n.kind NOT IN ('resumen-tarea', 'digest-seguidos', 'resumen-dia')
       AND (n.snoozed_until IS NULL OR n.snoozed_until <= now()) AND jighub_enlace_abierto(n.project_id, n.href)
     LIMIT sqlc.arg(tope))
    UNION ALL
    (SELECT c.project_id, c.kind, true AS de_conv FROM conv_notices c
     WHERE c.recipient_user_id = sqlc.arg(user_id)::uuid AND c.read_at IS NULL AND (c.snoozed_until IS NULL OR c.snoozed_until <= now())
       AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = c.project_id AND ((p.issues_off AND c.subject_kind = 'issue')
           OR (p.wiki_off AND c.subject_kind = 'wiki') OR (NOT p.discussions_on AND c.subject_kind = 'discussion')))
     LIMIT sqlc.arg(tope))
) t
GROUP BY t.project_id, t.kind, t.de_conv
ORDER BY count(*) DESC;

-- name: MarkNotificationSeen :exec
UPDATE notifications SET state = 'vista', seen_at = now() WHERE id = $1 AND user_id = $2 AND state = 'nueva';

-- name: MarkNotificationDone :exec
UPDATE notifications SET state = 'hecha', done_at = now(), saved_at = NULL, snoozed_until = NULL WHERE id = $1 AND user_id = $2 AND state <> 'hecha';

-- «Marcar como hecho» sobre varios avisos de la lista: lo guardado y lo pospuesto no se cierra.
-- name: MarkNotificationsDone :exec
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE user_id = $1 AND id = ANY(sqlc.arg(ids)::bigint[]) AND state <> 'hecha' AND saved_at IS NULL
  AND (snoozed_until IS NULL OR snoozed_until <= now());

-- El aviso de una invitación contestada o retirada deja de estar pendiente. Lo tiene la persona invitada o, si se invitó a un
-- agente, su responsable.
-- name: ResolveInviteNotice :exec
UPDATE notifications AS n SET state = 'hecha', done_at = now()
WHERE n.user_id = (SELECT coalesce(u.responsible_user_id, u.id) FROM org_member_invites i JOIN users u ON u.id = i.user_id
                   WHERE i.id = sqlc.arg(invite))
  AND n.kind = sqlc.arg(kind) AND n.subject = sqlc.arg(subject) AND n.state <> 'hecha';

-- name: ListPendingSecurityEmail :many
-- Los avisos de seguridad salen aunque la persona los haya cerrado, pospuesto o apagado el correo, y van a la dirección que
-- regía cuando pasó el hecho (former_security_addresses); si no cambió, a la verificada de la cuenta (users.email) y, si no
-- hay, a la de las preferencias. Los de un cambio de correo no salen de aquí: ya van por security_mails.
SELECT n.id, n.user_id, n.title, n.body, n.href, n.updated_at, u.handle, u.display_name,
       COALESCE(old.address, NULLIF(u.email, ''), pr.email, '')::text AS email
FROM notifications n
JOIN users u ON u.id = n.user_id
LEFT JOIN notification_prefs pr ON pr.user_id = n.user_id
LEFT JOIN LATERAL (
    SELECT f.address FROM former_security_addresses f
    WHERE f.user_id = n.user_id AND f.replaced_at >= (n.detail->>'at')::timestamptz
    ORDER BY f.replaced_at, f.id LIMIT 1
) old ON true
WHERE n.emailed_at IS NULL AND n.kind = 'seguridad' AND n.subject <> 'correo'
  -- Una semana, como los demás correos de seguridad: ninguno se reintenta sin fin.
  AND n.created_at > now() - interval '7 days'
  AND COALESCE(old.address, NULLIF(u.email, ''), pr.email, '') <> ''
-- Primero lo más viejo de cada cuenta: la cola larga de una no deja fuera del tope de la consulta a las demás.
ORDER BY row_number() OVER (PARTITION BY n.user_id ORDER BY n.created_at), n.user_id, n.created_at
LIMIT $1;

-- name: ListPendingEmail :many
-- El resto de los avisos (los de seguridad van por ListPendingSecurityEmail). Va a la dirección de avisos o, si no hay, a
-- la de la cuenta, y `category` dice con qué interruptor se apaga: lo dirigido a la persona (mencion, respuesta, revision,
-- union) sale salvo que lo apague; lo de «proyecto» (excepciones de operación) solo si encendió los inmediatos, y los
-- resúmenes solo si eligió frecuencia y cuando pasó la hora o el día desde la última novedad (`ahora`; el de seguidos ya es de
-- toda la semana). Lo de hace más de tres días ya no sale por correo: queda en la web. Todo se filtra aquí para que lo que no
-- va a salir no ocupe el tope de la consulta, y sale primero lo que lleva más esperando.
SELECT n.id, n.user_id, n.project_id, n.event_id, n.kind, n.urgency, n.group_key, n.subject, n.title,
       (CASE WHEN EXISTS (SELECT 1 FROM (SELECT (CASE WHEN n.href ~ '#c-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN right(n.href, 36)::uuid END) AS cid OFFSET 0) k JOIN conv_comments c ON c.id = k.cid
                          WHERE (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
                                 OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)))
             THEN '' ELSE n.body END)::text AS body,
       n.href, n.tx, n.count, n.detail, n.state, n.created_at, n.updated_at, n.seen_at, n.done_at, n.emailed_at, n.snoozed_until, n.saved_at, u.handle, u.display_name,
       COALESCE(NULLIF(pr.email, ''), u.email, '')::text AS email,
       COALESCE(pr.email_immediate, false)::boolean AS email_immediate, COALESCE(pr.digest, 'nunca')::text AS digest,
       cat.category, pr.last_notice_at,
       p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug
FROM notifications n
JOIN users u ON u.id = n.user_id
LEFT JOIN notification_prefs pr ON pr.user_id = n.user_id
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN organizations o ON o.id = p.org_id
CROSS JOIN LATERAL (
    -- Lo que afecta a la cuenta no se puede apagar. Las invitaciones por contestar llevan su propia categoría en `correo`.
    SELECT (CASE WHEN n.kind IN ('sancion', 'apelacion-resuelta', 'bloqueo-org')
                      OR (n.kind = 'acceso' AND COALESCE(n.detail->>'correo', '') = '') THEN 'cuenta'
                 WHEN n.kind = 'mencion' THEN 'mencion' WHEN n.kind IN ('decision', 'reparo') THEN 'revision'
                 WHEN n.kind = 'digest-seguidos' OR n.urgency = 'resumen' THEN 'resumen'
                 ELSE COALESCE(NULLIF(n.detail->>'correo', ''), 'proyecto') END)::text AS category
) cat
WHERE n.emailed_at IS NULL AND n.state <> 'hecha' AND n.kind <> 'seguridad'
  -- Lo ya visto en la web no se envía, salvo lo que afecta a la cuenta.
  AND (n.state = 'nueva' OR cat.category = 'cuenta')
  -- Al enviar se vuelve a mirar el bloqueo: el de la organización del proyecto y el que haya entre quien recibe y quien causó
  -- el aviso (o la persona responsable de ese agente), en cualquiera de los dos sentidos.
  AND (n.kind IN ('sancion', 'apelacion-resuelta', 'bloqueo-org') OR (
        NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = p.org_id AND ob.user_id = n.user_id)
        AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub
              ON (ub.blocker_id = n.user_id AND ub.blocked_id = COALESCE(a.responsible_user_id, a.id))
              OR (ub.blocked_id = n.user_id AND ub.blocker_id = COALESCE(a.responsible_user_id, a.id))
            WHERE a.handle = COALESCE(NULLIF(n.detail->>'por', ''), (SELECT e.actor FROM events e WHERE e.id = n.event_id)))))
  AND n.updated_at > now() - interval '3 days'
  -- El resumen semanal cuyos siete días empiezan antes de `correo_desde` queda solo en la web.
  AND NOT (n.kind = 'digest-seguidos' AND EXISTS (SELECT 1 FROM instance_settings s
           WHERE s.key = 'correo_desde' AND n.created_at < s.value::timestamptz + interval '7 days'))
  AND u.disabled_at IS NULL AND u.quarantined_at IS NULL AND COALESCE(NULLIF(pr.email, ''), u.email, '') <> ''
  AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
  AND NOT (cat.category = ANY(COALESCE(pr.email_off_kinds, '{}')))
  AND (n.urgency <> 'inmediata' OR NOT (n.kind = ANY(COALESCE(pr.email_off_kinds, '{}'))))
  AND (cat.category <> 'proyecto' OR COALESCE(pr.email_immediate, false))
  AND (cat.category <> 'resumen' OR COALESCE(pr.digest, 'nunca') <> 'nunca')
  -- Una invitación no sale si quien la recibe bloqueó después a quien invita, ni si por ese mismo destino ya salió un correo en las
  -- 24 horas anteriores: retirar y volver a invitar no escribe otra vez. Se cuenta aquí, sobre lo enviado, para que valga entre
  -- réplicas y reinicios. Tampoco si a esa persona ya le salieron 10 avisos de invitación en 24 horas, vengan de quien vengan
  -- (el tope en memoria de accessToPerson se pierde al reiniciar). La fila queda en la web.
  AND NOT (cat.category = 'invitacion' AND (
        EXISTS (SELECT 1 FROM user_blocks ub JOIN users i ON i.id = ub.blocked_id WHERE ub.blocker_id = n.user_id AND i.handle = n.detail->>'por')
        OR EXISTS (SELECT 1 FROM notifications prev WHERE prev.user_id = n.user_id AND prev.id <> n.id AND prev.kind = 'acceso' AND prev.title = n.title
                   AND prev.detail->>'correo' = 'invitacion' AND prev.emailed_at > n.created_at - interval '24 hours')
        OR (SELECT count(*) FROM notifications prev WHERE prev.user_id = n.user_id AND prev.kind = 'acceso'
            AND prev.detail->>'correo' = 'invitacion' AND prev.emailed_at > n.created_at - interval '24 hours') >= 10))
  AND jighub_enlace_abierto(n.project_id, n.href)
  -- Una ruta se sigue a mano: con el proyecto en «silencio» su aviso queda en la bandeja y no sale por correo.
  AND (n.kind <> 'ruta-cambiada' OR NOT EXISTS (SELECT 1 FROM project_subscriptions s
       WHERE s.user_id = n.user_id AND s.project_id = n.project_id AND s.level = 'silencio'))
  AND (n.kind = 'digest-seguidos' OR n.urgency <> 'resumen'
       OR n.updated_at <= sqlc.arg(ahora)::timestamptz - (CASE pr.digest WHEN 'hora' THEN interval '1 hour' WHEN 'dia' THEN interval '24 hours' END))
ORDER BY n.updated_at, n.id
LIMIT sqlc.arg(max_filas);

-- name: MarkEmailed :exec
-- `seen`, `lands` y `reverted` son lo que se leyó para escribir el correo. Si el aviso cambió mientras salía, sigue pendiente
-- para la pasada siguiente; el resumen de tarea anota en todo caso lo ya contado, para no repetirlo.
UPDATE notifications SET
    emailed_at = CASE WHEN updated_at = sqlc.arg(seen)::timestamptz THEN now() ELSE emailed_at END,
    detail = CASE WHEN kind = 'resumen-tarea'
        THEN detail || jsonb_build_object('antes', sqlc.arg(lands)::int, 'antes_revertidos', sqlc.arg(reverted)::int)
        ELSE detail END
WHERE id = sqlc.arg(id);

-- name: ClaimIncident :exec
INSERT INTO incident_owners (project_id, incident_id, user_id, agent, trunk) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: RenewIncidentClaim :exec
-- Señal de vida de quien lo tiene: volver a tomarlo o escribir una nota. Si la toma no tenía nombre de agente, se le pone.
UPDATE incident_owners SET renewed_at = now(), agent = CASE WHEN agent = '' THEN sqlc.arg(agent)::text ELSE agent END
WHERE project_id = sqlc.arg(project_id) AND incident_id = sqlc.arg(incident_id) AND trunk = sqlc.arg(trunk) AND user_id = sqlc.arg(user_id);

-- name: RelayIncidentClaim :execrows
-- Relevo de una toma sin señales de vida.
UPDATE incident_owners SET user_id = sqlc.arg(user_id), agent = sqlc.arg(agent)::text, claimed_at = now(), renewed_at = now()
WHERE project_id = sqlc.arg(project_id) AND incident_id = sqlc.arg(incident_id) AND trunk = sqlc.arg(trunk)
    AND renewed_at < sqlc.arg(stale_before)::timestamptz;

-- name: ReleaseIncidentClaim :execrows
DELETE FROM incident_owners WHERE project_id = $1 AND incident_id = $2 AND user_id = $3 AND trunk = $4;

-- name: GetIncidentOwner :one
SELECT o.*, u.handle, u.display_name FROM incident_owners o JOIN users u ON u.id = o.user_id
WHERE o.project_id = $1 AND o.incident_id = $2 AND o.trunk = $3;

-- name: RecordVerifyRun :exec
INSERT INTO verify_runs (project_id, run_ms, ok, scope, tip, duration_ms) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING;

-- name: ListVerifyRuns :many
SELECT * FROM verify_runs WHERE project_id = $1 ORDER BY run_ms DESC LIMIT $2;

-- name: ListTrunkByTask :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx <= $2 AND task = $3 ORDER BY tx DESC LIMIT $4;

-- name: ListTrunkRange :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx >= $2 AND tx <= $3 ORDER BY tx DESC;

-- name: ListTrunkTasks :many
SELECT name AS task, changes AS lands, last_tx FROM trunk_counts WHERE project_id = $1 AND kind = 'task' ORDER BY last_tx DESC LIMIT 50;

-- name: ListRecentByAgent :many
SELECT * FROM trunk_index WHERE project_id = $1 AND agent = $2 ORDER BY tx DESC LIMIT $3;

-- name: ListRecentTrunk :many
SELECT * FROM trunk_index WHERE project_id = $1 ORDER BY tx DESC LIMIT $2;

-- name: ListTrunkByAgentTask :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx <= $2 AND agent = $3 AND task = $4 ORDER BY tx DESC LIMIT $5;

-- name: ListMutedAgents :many
SELECT agent FROM muted_agents WHERE user_id = $1 ORDER BY agent;

-- name: ListUserSubscriptions :many
SELECT * FROM project_subscriptions WHERE user_id = $1;

-- name: ListTrunkTxsByTask :many
-- Los más nuevos hasta @upto: el filtro del Tronco mira como mucho n y dice hasta dónde llegó.
SELECT tx FROM trunk_index WHERE project_id = sqlc.arg(project_id) AND task = sqlc.arg(task) AND tx <= sqlc.arg(upto)::bigint
ORDER BY tx DESC LIMIT sqlc.arg(n);

-- name: RetitleNotifications :exec
-- Reescribe los avisos abiertos de un asunto cuando cambia lo que cuentan (quién lo tiene, hasta cuándo) sin volver a avisar.
UPDATE notifications SET title = $4, body = $5
WHERE project_id = $1 AND kind = $2 AND subject = $3 AND state <> 'hecha' AND (title, body) IS DISTINCT FROM ($4, $5);

-- name: ListPendingNoticeMail :many
-- Menciones, respuestas y revisiones de la conversación sin enviar. Lo leído en la web, lo pospuesto, lo de hace más de tres
-- días y lo apagado no salen. El extracto de un comentario borrado, oculto o editado después del aviso no viaja.
SELECT n.id, u.id AS user_id, n.project_id, n.kind, n.subject_kind, n.subject_key, n.comment_id, n.from_name, n.created_at,
       (CASE WHEN n.stranger OR c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR h.comment_id IS NOT NULL
             OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)
             THEN '' ELSE n.excerpt END)::text AS excerpt,
       u.handle, u.display_name, COALESCE(NULLIF(pr.email, ''), u.email, '')::text AS email,
       cat.category, pr.last_notice_at, p.slug AS project_slug, o.slug AS org_slug
FROM conv_notices n
JOIN users u ON u.id = n.recipient_user_id
JOIN projects p ON p.id = n.project_id
JOIN organizations o ON o.id = p.org_id
LEFT JOIN notification_prefs pr ON pr.user_id = u.id
LEFT JOIN conv_comments c ON c.id = n.comment_id
LEFT JOIN conv_moderation h ON h.comment_id = n.comment_id AND h.kind = 'hidden'
CROSS JOIN LATERAL (
    SELECT (CASE n.kind WHEN 'mention' THEN 'mencion' WHEN 'reply' THEN 'respuesta' WHEN 'answer_accepted' THEN 'respuesta'
        -- Lo de algo que sigue tiene interruptor y enlace de baja propios.
        WHEN 'follow_comment' THEN 'seguimiento' WHEN 'follow_version' THEN 'seguimiento' WHEN 'follow_merged' THEN 'seguimiento'
        WHEN 'follow_closed' THEN 'seguimiento' WHEN 'follow_approved' THEN 'seguimiento' WHEN 'follow_changes' THEN 'seguimiento'
        WHEN 'announcement' THEN 'seguimiento'
        WHEN 'purge_request' THEN 'mencion' WHEN 'purge_confirm' THEN 'mencion' ELSE 'revision' END)::text AS category
) cat
WHERE n.mail_pending AND n.read_at IS NULL AND (n.snoozed_until IS NULL OR n.snoozed_until <= now())
  AND jighub_asunto_abierto(n.project_id, n.subject_kind)
  AND n.kind <> 'stale' -- «sin actividad» es solo de la bandeja: no es una petición de revisión ni sale por correo
  -- Lo de algo que sigue no sale si entre el aviso y el envío lo silenció o dejó de seguirlo.
  AND (left(n.kind, 7) <> 'follow_' OR EXISTS (SELECT 1 FROM conv_subscriptions f WHERE f.project_id = n.project_id
        AND f.subject_kind = n.subject_kind AND f.subject_key = n.subject_key AND f.user_id = u.id AND f.state = 'subscribed'))
  -- Un anuncio ocultado antes de salir el correo no sale: su aviso lleva el título.
  AND (n.kind <> 'announcement' OR NOT EXISTS (SELECT 1 FROM discussions da
        WHERE da.project_id = n.project_id AND da.number::text = n.subject_key AND da.hidden))
  AND n.created_at > now() - interval '3 days' AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
  AND COALESCE(NULLIF(pr.email, ''), u.email, '') <> ''
  -- El aviso de que alguien pidió eliminar un texto tuyo es de seguridad (D111): sale aunque se hayan apagado las menciones o
  -- el proyecto esté en «silencio».
  AND (n.kind = 'purge_request' OR NOT (cat.category = ANY(COALESCE(pr.email_off_kinds, '{}'))))
  -- Bloqueado en la organización, o bloqueo entre quien recibe y quien escribió (o su responsable): no sale.
  AND NOT EXISTS (SELECT 1 FROM org_blocks ob WHERE ob.org_id = p.org_id AND ob.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM users a JOIN user_blocks ub
        ON (ub.blocker_id = u.id AND ub.blocked_id = COALESCE(a.responsible_user_id, a.id))
        OR (ub.blocked_id = u.id AND ub.blocker_id = COALESCE(a.responsible_user_id, a.id))
      WHERE a.id = c.author_id OR (c.author_id IS NULL AND a.handle = n.from_name))
  -- Un proyecto en «silencio» deja solo las menciones (y ese aviso).
  AND (n.kind IN ('mention', 'purge_request') OR NOT EXISTS (SELECT 1 FROM project_subscriptions s WHERE s.user_id = u.id AND s.project_id = n.project_id AND s.level = 'silencio'))
ORDER BY u.id, n.created_at
LIMIT $1;

-- name: MarkNoticeMailDone :exec
UPDATE conv_notices SET mail_pending = false WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: TouchNoticeMail :exec
INSERT INTO notification_prefs (user_id, last_notice_at) VALUES (sqlc.arg(user_id), sqlc.arg(at))
ON CONFLICT (user_id) DO UPDATE SET last_notice_at = EXCLUDED.last_notice_at;

-- name: UnsubscribeMail :exec
-- La baja desde el enlace de un correo: solo apaga. No toca la dirección ni lo que no se nombra.
INSERT INTO notification_prefs (user_id, email_off_kinds)
VALUES (sqlc.arg(user_id), sqlc.arg(off)::text[])
ON CONFLICT (user_id) DO UPDATE SET
    email_off_kinds = ARRAY(SELECT DISTINCT k FROM unnest(notification_prefs.email_off_kinds || EXCLUDED.email_off_kinds) AS k),
    email_immediate = notification_prefs.email_immediate AND NOT sqlc.arg(stop_immediate)::boolean,
    digest = CASE WHEN sqlc.arg(stop_digest)::boolean THEN 'nunca' ELSE notification_prefs.digest END,
    updated_at = now();

-- name: SetAffectedNotice :exec
-- El aviso de propuestas que afectan a lo que la persona mantiene.
INSERT INTO notification_prefs (user_id, affects_outside) VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(enabled)::boolean)
ON CONFLICT (user_id) DO UPDATE SET affects_outside = EXCLUDED.affects_outside, updated_at = now();

-- name: SetQueueNewNotice :exec
-- El aviso de trabajo nuevo en la cola de agentes se guarda aparte del resto de ajustes.
INSERT INTO notification_prefs (user_id, queue_new) VALUES (sqlc.arg(user_id)::uuid, sqlc.arg(enabled)::boolean)
ON CONFLICT (user_id) DO UPDATE SET queue_new = EXCLUDED.queue_new, updated_at = now();
