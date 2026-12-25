-- La cola de trabajo para agentes (migración 20261231620100_cola_de_agentes.sql, internal/issues/cola.go).
-- «Pendiente de pruebas» es un `fixes` que ya entró y espera @verde: ese issue no se reparte, no caduca ni cuenta para los topes.

-- name: QueuePut :execrows
-- Sin `needs`, `folders`, `size` o `level` (NULL) se queda lo que el issue ya pedía; una lista vacía o un 0 lo quitan.
INSERT INTO issue_queue (issue_id, project_id, priority, added_by, needs, folders, size, level)
VALUES (sqlc.arg(issue_id), sqlc.arg(project_id), sqlc.arg(priority), sqlc.narg(added_by), COALESCE(sqlc.narg(needs)::text[], '{}'),
    COALESCE(sqlc.narg(folders)::text[], '{}'), COALESCE(sqlc.narg(size)::smallint, 0), COALESCE(sqlc.narg(level)::smallint, 0))
ON CONFLICT (issue_id) DO UPDATE SET priority = EXCLUDED.priority, added_by = EXCLUDED.added_by, needs = COALESCE(sqlc.narg(needs)::text[], issue_queue.needs),
    folders = COALESCE(sqlc.narg(folders)::text[], issue_queue.folders), size = COALESCE(sqlc.narg(size)::smallint, issue_queue.size),
    level = COALESCE(sqlc.narg(level)::smallint, issue_queue.level),
    changed = false, released_by = '', release_reason = '', released_at = NULL, tries = 0, relays = 0, clash_since = NULL,
    -- El puesto puesto a mano era dentro de su prioridad: al cambiarla se pierde.
    manual_rank = CASE WHEN issue_queue.priority = EXCLUDED.priority THEN issue_queue.manual_rank END;

-- name: QueueCount :one
SELECT count(*) FROM issue_queue WHERE project_id = $1;

-- name: QueueRemove :one
DELETE FROM issue_queue WHERE issue_id = $1 RETURNING holder, holder_assigned;

-- name: QueueEntry :one
SELECT holder, holder_user, holder_owner, holder_assigned, taken_at, relays, progress_done, progress_remaining, progress_where, progress_hidden
FROM issue_queue WHERE issue_id = $1 FOR UPDATE;

-- name: QueueSave :exec
-- El estado de trabajo de quien lo tiene (cola_estado.go).
UPDATE issue_queue SET progress_done = sqlc.arg(done), progress_remaining = sqlc.arg(remaining), progress_where = sqlc.arg(jig_where),
    progress_hidden = sqlc.arg(hidden), progress_at = sqlc.arg(now)::timestamptz
WHERE issue_id = sqlc.arg(issue_id);

-- name: QueuePeek :one
SELECT q.priority, q.holder, q.needs, q.folders, q.size, q.level, q.tries, q.release_reason,
    COALESCE(s.max_tries, sqlc.arg(max_tries)::int)::int AS max_tries
FROM issue_queue q LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
WHERE q.issue_id = sqlc.arg(issue_id);

-- name: QueueClosedTake :one
-- Lo que tenía en la cola un issue que cerró un cambio ahora revertido (cola_vuelta.go), si debe volver; se pide antes de
-- reabrirlo, que lo olvida. No vuelve si su proyecto o el del cambio está archivado o sin enlace. Si el arreglo se repuso ni
-- siquiera se reabre (issues/repuesto.go).
DELETE FROM issue_queue_closed c
WHERE c.issue_id = sqlc.arg(issue_id)
  AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id IN (c.project_id, sqlc.arg(land_project_id)::uuid)
      AND (p.archived_at IS NOT NULL OR p.jigd_unlinked_name IS NOT NULL OR p.jigd_doubt_ms IS NOT NULL))
RETURNING *;

-- name: QueueClosedHolder :one
-- Con qué nombre se tenía al cerrarse: lo anotó issue_queue_done en la misma transacción (y el borrado de cuentas lo firma ahí).
SELECT holder, taken_at FROM issue_queue_done WHERE issue_id = sqlc.arg(issue_id) AND done_at = sqlc.arg(done_at)
ORDER BY id DESC LIMIT 1;

-- name: QueueRestore :execrows
-- Devuelve a la cola, libre, lo que tenía. Si ya está, no toca nada.
INSERT INTO issue_queue (issue_id, project_id, priority, needs, folders, size, level, manual_rank, added_by, added_at, tries, relays,
    changed, release_reason, released_at)
VALUES (sqlc.arg(issue_id), sqlc.arg(project_id), sqlc.arg(priority), sqlc.arg(needs), sqlc.arg(folders), sqlc.arg(size), sqlc.arg(level),
    sqlc.narg(manual_rank), sqlc.narg(added_by), sqlc.arg(added_at), sqlc.arg(tries), sqlc.arg(relays), sqlc.arg(changed),
    sqlc.arg(release_reason), sqlc.arg(released_at)::timestamptz)
ON CONFLICT (issue_id) DO NOTHING;

-- name: QueueProjects :many
SELECT DISTINCT project_id FROM issue_queue;

-- name: QueueProjectsIn :many
-- QueueProjects solo entre unos proyectos: lo que puede ver quien mira.
SELECT DISTINCT project_id FROM issue_queue WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]);

-- name: QueueSettings :one
SELECT s.lease_hours, s.per_agent, s.per_owner, s.per_project, s.max_queued, s.max_tries, s.clash_wait, s.paused_at, s.pause_reason,
    COALESCE(u.handle::text, '')::text AS paused_handle
FROM issue_queue_settings s LEFT JOIN users u ON u.id = s.paused_by WHERE s.project_id = $1;

-- name: QueuePause :execrows
-- Sin fila de ajustes se crea con los de fábrica. Ya pausado no cambia: se queda quién y desde cuándo (cola_pausa.go).
INSERT INTO issue_queue_settings (project_id, lease_hours, per_agent, per_owner, per_project, max_queued, max_tries, paused_at, paused_by, pause_reason)
VALUES (sqlc.arg(project_id), sqlc.arg(lease_hours), sqlc.arg(per_agent), sqlc.arg(per_owner), sqlc.arg(per_project), sqlc.arg(max_queued),
    sqlc.arg(max_tries), sqlc.arg(now)::timestamptz, sqlc.arg(by_user)::uuid, sqlc.arg(reason)::text)
ON CONFLICT (project_id) DO UPDATE SET paused_at = EXCLUDED.paused_at, paused_by = EXCLUDED.paused_by, pause_reason = EXCLUDED.pause_reason,
    updated_at = now()
WHERE issue_queue_settings.paused_at IS NULL;

-- name: QueueResume :execrows
UPDATE issue_queue_settings SET paused_at = NULL, paused_by = NULL, pause_reason = '', updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND paused_at IS NOT NULL;

-- name: QueuePausedIn :many
-- De los proyectos dados, los que tienen el reparto pausado, para «me toca revisar».
SELECT project_id, paused_at::timestamptz AS paused_at, pause_reason FROM issue_queue_settings
WHERE paused_at IS NOT NULL AND project_id = ANY(sqlc.arg(project_ids)::uuid[])
ORDER BY paused_at, project_id;

-- name: QueueSettingsSet :exec
INSERT INTO issue_queue_settings (project_id, lease_hours, per_agent, per_owner, per_project, max_queued, max_tries, clash_wait)
VALUES (sqlc.arg(project_id), sqlc.arg(lease_hours), sqlc.arg(per_agent), sqlc.arg(per_owner), sqlc.arg(per_project), sqlc.arg(max_queued), sqlc.arg(max_tries),
    sqlc.arg(clash_wait))
ON CONFLICT (project_id) DO UPDATE SET lease_hours = EXCLUDED.lease_hours, per_agent = EXCLUDED.per_agent, per_owner = EXCLUDED.per_owner,
    per_project = EXCLUDED.per_project, max_queued = EXCLUDED.max_queued, max_tries = EXCLUDED.max_tries, clash_wait = EXCLUDED.clash_wait,
    updated_at = now();

-- name: QueueOrder :many
-- Los de la misma prioridad que el issue dado, en el orden de la lista; `free` dice cuáles no tiene nadie.
SELECT q.issue_id, (q.holder = '')::boolean AS free
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND i.state = 'open'
  AND q.priority = (SELECT x.priority FROM issue_queue x WHERE x.issue_id = sqlc.arg(issue_id))
ORDER BY q.manual_rank NULLS LAST, q.added_at, i.number;

-- name: QueueSetRank :exec
UPDATE issue_queue SET manual_rank = sqlc.narg(manual_rank) WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueNext :one
-- El siguiente que puede tomar `agent`: abierto, sin cambios desde que se puso, no soltado por él, sin otro asignado, sin
-- bloqueador abierto, sin pendiente de pruebas y que encaje con lo declarado (`can`, `can_folders`, `max_size`, `level`; como
-- QueueItem.fits) y con las reglas del agente (`rule_labels`, `rule_folders`, que además exigen que el issue diga sus carpetas).
-- Entre iguales de prioridad, primero lo que una persona ordenó a mano; del resto, lo más exigente (nivel, lo que pide saber y
-- talla: quien puede mucho no se lleva lo que cualquiera puede hacer). Lo que otra transacción tiene en la mano se salta.
-- `postponed` son los que se dejan para después porque otro está en sus carpetas (cola_choques.go); nunca NULL.
-- `gone` son las cuentas asignadas que ya no pueden leer el proyecto y `gone_askers` las que preguntaron y ya no pueden
-- trabajar en él (cola_sin_acceso.go): ni unas ni otras frenan.
SELECT i.id, i.number, q.needs, q.folders, q.size, q.level
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND q.holder = '' AND NOT q.changed AND i.state = 'open'
  AND lower(q.released_by) <> lower(sqlc.arg(agent)::text)
  AND q.needs <@ sqlc.arg(can)::text[]
  AND (cardinality(sqlc.arg(can_folders)::text[]) = 0 OR jighub_carpetas_dentro(q.folders, sqlc.arg(can_folders)::text[]))
  AND (sqlc.arg(max_size)::smallint = 0 OR q.size <= sqlc.arg(max_size)::smallint)
  AND q.level <= sqlc.arg(level)::smallint
  AND (cardinality(sqlc.arg(rule_folders)::text[]) = 0 OR (cardinality(q.folders) > 0 AND jighub_carpetas_dentro(q.folders, sqlc.arg(rule_folders)::text[])))
  AND (cardinality(sqlc.arg(rule_labels)::text[]) = 0 OR EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
      WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND lower(l.name) = ANY(sqlc.arg(rule_labels)::text[])))
  AND q.tries < sqlc.arg(max_tries)::int
  -- Pasado de su tope (cola_tope.sql): espera a una persona.
  AND NOT EXISTS (SELECT 1 FROM issue_queue_caps c WHERE c.issue_id = i.id
      AND jighub_cola_pasada(c.max_tokens, c.spent_tokens + c.take_tokens, c.max_minutes, c.spent_seconds))
  AND NOT (i.number = ANY(sqlc.arg(postponed)::int[]))
  AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) <> lower(sqlc.arg(agent)::text)
      AND NOT COALESCE(a.user_id = ANY(sqlc.arg(gone)::uuid[]), false))
  AND NOT EXISTS (SELECT 1 FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id WHERE x.blocked_id = i.id AND b.state = 'open')
  -- Ni un bloqueador abierto en otro proyecto de los que el agente puede leer (los demás no le frenan: lo delataría).
  AND NOT EXISTS (SELECT 1 FROM issue_cross_links cx JOIN issues cb ON cb.id = cx.from_id WHERE cx.kind = 'blocks' AND cx.to_id = i.id AND cb.state = 'open' AND cb.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))
  -- Repartido: mientras un sub-issue abierto esté en la cola o en manos de otro, el padre no se da (se haría dos veces).
  AND NOT EXISTS (SELECT 1 FROM issue_parents ip JOIN issues c ON c.id = ip.child_id WHERE ip.parent_id = i.id AND c.state = 'open'
      AND (EXISTS (SELECT 1 FROM issue_queue cq WHERE cq.issue_id = c.id)
           OR EXISTS (SELECT 1 FROM issue_assignees ca WHERE ca.issue_id = c.id AND lower(ca.name) <> lower(sqlc.arg(agent)::text)
               AND NOT COALESCE(ca.user_id = ANY(sqlc.arg(gone)::uuid[]), false))))
  -- Con una pregunta «bloqueado» sin contestar de quien ya lo tuvo, otro chocaría con lo mismo: espera a la persona. Solo de
  -- quien lo tuvo, para que preguntar no sirva para frenar lo que nunca se tomó.
  AND NOT EXISTS (SELECT 1 FROM agent_questions aq WHERE aq.issue_id = i.id AND aq.state = 'waiting' AND aq.blocked AND aq.expires_at > now()
      AND NOT COALESCE(aq.asker = ANY(sqlc.arg(gone_askers)::uuid[]), false)
      AND EXISTS (SELECT 1 FROM issue_queue_attempts t WHERE t.issue_id = i.id AND lower(t.agent) = lower(aq.agent)))
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')
ORDER BY q.priority DESC, q.manual_rank NULLS LAST, q.level DESC, cardinality(q.needs) DESC, q.size DESC, q.added_at, i.number
LIMIT 1
FOR UPDATE OF q, i SKIP LOCKED;

-- name: QueueHeld :one
SELECT
    count(*) FILTER (WHERE lower(q.holder) = lower(sqlc.arg(agent)::text) AND q.holder_owner = sqlc.arg(owner)::uuid) AS by_agent,
    count(*) FILTER (WHERE q.holder_owner = sqlc.arg(owner)::uuid) AS by_owner,
    count(*) AS total
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND q.holder <> ''
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending');

-- name: QueueTake :exec
UPDATE issue_queue SET holder = sqlc.arg(holder), holder_user = sqlc.arg(holder_user), holder_owner = sqlc.arg(holder_owner),
    holder_assigned = sqlc.arg(assigned), taken_at = sqlc.arg(now)::timestamptz, expires_at = sqlc.arg(expires)::timestamptz,
    released_by = '', release_reason = '', released_at = NULL, clash_since = NULL,
    progress_done = '', progress_remaining = '', progress_where = '', progress_hidden = false, progress_at = NULL
WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueNewsSinceTaken :one
-- Lo que cambió en el issue desde que se tomó, para quien lo tiene: comentarios a la vista de otros, título o descripción
-- reescritos (`changed`, que marcar casillas no toca) y si ahora lo bloquea otro abierto del proyecto.
SELECT q.changed AS text_changed,
    EXISTS (SELECT 1 FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id WHERE x.blocked_id = i.id AND b.state = 'open')::boolean AS blocked,
    (SELECT count(*) FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
        AND c.created_at > q.taken_at AND c.role = 'comment' AND c.author_kind <> 'system' AND c.deleted_at IS NULL AND c.pending_by IS NULL
        AND lower(c.author_name) <> lower(q.holder)
        AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))::int AS comments
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND i.number = sqlc.arg(number);

-- name: QueueUnmatchedProjects :many
-- Proyectos con algo libre que ya lleva esperando, o contado como sin quien lo tome, para la pasada de fondo.
SELECT p.id, p.org_id, p.slug::text AS slug, o.slug::text AS org_slug
FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.id IN (
    SELECT q.project_id FROM issue_queue q
    WHERE q.unmatched_told IS NOT NULL OR q.holder = '' AND q.added_at <= sqlc.arg(added_before)::timestamptz)
  AND p.archived_at IS NULL AND p.id > sqlc.arg(after)::uuid
ORDER BY p.id
LIMIT sqlc.arg(max_rows)::int;

-- name: QueueUnmatchedTell :many
-- Anota lo que no puede tomar nadie y devuelve solo lo que no estaba anotado: eso es lo que se avisa.
UPDATE issue_queue q SET unmatched_told = sqlc.arg(now)::timestamptz FROM issues i
WHERE i.id = q.issue_id AND q.project_id = sqlc.arg(project_id) AND i.number = ANY(sqlc.arg(numbers)::int[]) AND q.unmatched_told IS NULL
RETURNING i.number;

-- name: QueueUnmatchedForget :exec
UPDATE issue_queue q SET unmatched_told = NULL FROM issues i
WHERE i.id = q.issue_id AND q.project_id = sqlc.arg(project_id) AND q.unmatched_told IS NOT NULL AND NOT (i.number = ANY(sqlc.arg(numbers)::int[]));

-- name: QueueRenew :exec
-- Nunca acorta: con una pregunta esperando, el plazo ya es más largo (preguntas.sql).
UPDATE issue_queue SET expires_at = GREATEST(expires_at, sqlc.arg(expires)::timestamptz) WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueFree :exec
UPDATE issue_queue SET holder = '', holder_user = NULL, holder_owner = NULL, holder_assigned = false, taken_at = NULL, expires_at = NULL,
    released_by = sqlc.arg(released_by), release_reason = sqlc.arg(reason), released_at = sqlc.arg(now)::timestamptz,
    tries = tries + CASE WHEN sqlc.arg(failed)::boolean THEN 1 ELSE 0 END,
    relays = relays + CASE WHEN sqlc.arg(relayed)::boolean THEN 1 ELSE 0 END,
    progress_done = '', progress_remaining = '', progress_where = '', progress_hidden = false, progress_at = NULL
WHERE issue_id = sqlc.arg(issue_id);

-- name: QueueAttemptAdd :exec
INSERT INTO issue_queue_attempts (project_id, issue_id, agent, written_by, outcome, tried, why, relay, remaining, jig_where, hidden, taken_at, ended_at)
VALUES (sqlc.arg(project_id), sqlc.arg(issue_id), sqlc.arg(agent), sqlc.narg(written_by), sqlc.arg(outcome), sqlc.arg(tried), sqlc.arg(why),
    sqlc.arg(relay), sqlc.arg(remaining), sqlc.arg(jig_where), sqlc.arg(hidden), sqlc.narg(taken_at), sqlc.arg(ended_at));

-- name: QueueAttemptsOf :many
-- Los últimos, del más nuevo al más antiguo; `total` es cuántos hubo.
SELECT a.id, a.agent, a.outcome, a.tried, a.why, a.relay, a.remaining, a.jig_where, a.hidden, a.taken_at, a.ended_at, COALESCE(u.handle::text, '')::text AS written_handle,
    (a.erased_at IS NOT NULL)::boolean AS erased, (count(*) OVER ())::int AS total
FROM issue_queue_attempts a LEFT JOIN users u ON u.id = a.written_by
WHERE a.project_id = sqlc.arg(project_id) AND a.issue_id = sqlc.arg(issue_id)
ORDER BY a.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: QueueRevertedFixes :many
-- Los cambios que decían arreglar este issue, se revirtieron y no se han repuesto, del más nuevo al más antiguo; `total` es
-- cuántos. Solo los entrados en el propio proyecto: los de otro tienen sus permisos.
SELECT o.tx, r.tx::bigint AS revert_tx, o.agent, o.motive, r.motive::text AS revert_motive, r.landed_at::timestamptz AS reverted_at,
    (count(*) OVER ())::int AS total
FROM issue_land_links l
JOIN trunk_index o ON o.project_id = l.project_id AND o.tx = l.tx
JOIN LATERAL (SELECT x.tx, x.motive, x.landed_at FROM trunk_index x
    WHERE x.project_id = l.project_id AND x.kind = 'revert' AND x.of_tx = l.tx ORDER BY x.tx DESC LIMIT 1) r ON true
WHERE l.project_id = sqlc.arg(project_id) AND l.issue_project_id = sqlc.arg(project_id) AND l.issue_number = sqlc.arg(number)
  -- `not_closed`: decía arreglarlo sin poder cerrarlo y quedó en mención.
  AND (l.rel = 'fixes' OR l.not_closed <> '')
  AND NOT EXISTS (SELECT 1 FROM trunk_index y WHERE y.project_id = l.project_id AND y.kind = 'revert' AND y.of_tx = r.tx)
ORDER BY r.tx DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: QueueAttemptWhy :one
-- El motivo de un intento que todavía tiene lo escrito, para borrarlo (también de la cola).
SELECT why FROM issue_queue_attempts
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND issue_id = sqlc.arg(issue_id) AND erased_at IS NULL
FOR UPDATE;

-- name: QueueAttemptErase :exec
-- Borra lo escrito y deja la fila: sigue contando como intento.
UPDATE issue_queue_attempts SET tried = '', why = '', remaining = '', jig_where = '', hidden = false, erased_by = sqlc.narg(erased_by), erased_at = sqlc.arg(now)::timestamptz
WHERE id = sqlc.arg(id);

-- name: QueueForgetReason :exec
-- El motivo del último intento está copiado en la entrada de la cola.
UPDATE issue_queue SET release_reason = '' WHERE issue_id = sqlc.arg(issue_id) AND release_reason = sqlc.arg(reason)::text;

-- name: QueueNoticeInfo :one
SELECT q.added_by, q.tries, COALESCE(s.max_tries, sqlc.arg(max_tries)::int)::int AS max_tries
FROM issue_queue q LEFT JOIN issue_queue_settings s ON s.project_id = q.project_id
WHERE q.issue_id = sqlc.arg(issue_id);

-- name: QueueNoticeBump :one
-- Sin inundar: un solo aviso abierto de la cola por persona, proyecto y asunto. Lo que va en resúmenes vuelve a salir en el
-- siguiente; lo inmediato no se manda otra vez.
UPDATE notifications SET count = count + 1, title = sqlc.arg(title), href = sqlc.arg(href), detail = sqlc.arg(detail), updated_at = now(),
    state = CASE WHEN state = 'vista' THEN 'nueva' ELSE state END, emailed_at = CASE WHEN urgency = 'resumen' THEN NULL ELSE emailed_at END
WHERE id = (SELECT n.id FROM notifications n
            WHERE n.user_id = sqlc.arg(user_id) AND n.project_id = sqlc.arg(project_id)::uuid AND n.kind = 'cola-agentes'
              AND n.subject = sqlc.arg(subject) AND n.state <> 'hecha'
            ORDER BY n.id DESC LIMIT 1)
RETURNING id;

-- name: QueueNoticesDone :exec
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'cola-agentes' AND subject = sqlc.arg(subject)::text AND state <> 'hecha';

-- name: QueueHolderProposals :many
-- Las propuestas que pueden sostener un reclamo vencido (cola_propuestas.go): del proyecto, de la cuenta que lo tiene o del agente
-- suyo con ese nombre, listas (un borrador no cuenta) y abiertas, o cerradas o unidas desde que lo tomó. Que pidan cerrar el
-- issue (`fixes`) lo mira quien llama. `alive_at`: cuándo lo tomó o, si es posterior, el último comentario publicado o veredicto
-- de una persona que no sea quien la abrió ni la cuenta que lo tiene: lo que el propio agente hace no cuenta como actividad.
SELECT p.number, p.title, p.state, p.merged_at,
    GREATEST(sqlc.arg(taken_at)::timestamptz,
        (SELECT max(c.created_at) FROM conv_comments c JOIN users w ON w.id = c.author_id AND w.kind = 'person'
         WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
           AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL
           AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
           AND c.author_id IS DISTINCT FROM p.author_id AND c.author_id <> sqlc.arg(holder_user)::uuid),
        (SELECT max(v.created_at) FROM proposal_verdicts v JOIN users r ON r.id = v.reviewer_id AND r.kind = 'person'
         WHERE v.proposal_id = p.id AND v.reviewer_id IS DISTINCT FROM p.author_id AND v.reviewer_id <> sqlc.arg(holder_user)::uuid))::timestamptz AS alive_at
FROM proposals p JOIN users a ON a.id = p.author_id AND a.disabled_at IS NULL
WHERE p.project_id = sqlc.arg(project_id) AND NOT p.draft
  AND (p.author_id = sqlc.arg(holder_user)::uuid
       OR (p.author_kind = 'agent' AND p.responsible_id = sqlc.arg(holder_user)::uuid AND lower(p.author_name) = lower(sqlc.arg(holder)::text)))
  AND (p.state = 'open' OR GREATEST(p.closed_at, p.merged_at) >= sqlc.arg(taken_at)::timestamptz)
ORDER BY p.number DESC
LIMIT 100;

-- name: QueueExpired :many
-- Los que pasaron su plazo. Con propuesta en revisión no caducan: quien llama les alarga el plazo (cola_propuestas.go).
-- `reverted_tx`: el cambio con «fixes» de este issue que entró mientras lo tenían y se revirtió (0: ninguno).
SELECT q.issue_id, i.number, q.holder, q.holder_user, q.holder_assigned, q.taken_at, q.progress_done, q.progress_remaining, q.progress_where, q.progress_hidden,
    COALESCE((SELECT l.tx FROM issue_land_links l JOIN trunk_index t ON t.project_id = l.project_id AND t.kind = 'revert' AND t.of_tx = l.tx
        WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.created_at >= q.taken_at
        ORDER BY l.tx DESC LIMIT 1), 0)::bigint AS reverted_tx
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND q.holder <> '' AND q.expires_at <= sqlc.arg(now)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')
FOR UPDATE OF q, i SKIP LOCKED;

-- name: QueueExpiredProjects :many
-- Los proyectos con algún plazo vencido, para la pasada de fondo. Mismas condiciones que QueueExpired.
SELECT p.id, p.org_id, p.slug::text AS slug, o.slug::text AS org_slug
FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.id IN (
    SELECT q.project_id FROM issue_queue q JOIN issues i ON i.id = q.issue_id
    WHERE q.holder <> '' AND q.expires_at <= sqlc.arg(now)::timestamptz
      AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending'))
ORDER BY p.id
LIMIT sqlc.arg(max_rows)::int;

-- name: QueueList :many
-- Lo tomado primero; lo libre, en el orden en que se reparte.
SELECT i.number, i.title, q.priority, q.needs, q.folders, q.size, q.level, q.tries, q.added_at, q.changed, q.holder, q.holder_user, q.holder_owner,
    q.taken_at, q.expires_at, q.released_by, q.release_reason, q.clash_since, q.progress_done, q.progress_remaining, q.progress_where, q.progress_at,
    COALESCE((SELECT array_agg(lower(l.name)) FROM label_applications la JOIN labels l ON l.id = la.label_id
        WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text)), '{}')::text[] AS labels,
    (EXISTS (SELECT 1 FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id WHERE x.blocked_id = i.id AND b.state = 'open')
     OR EXISTS (SELECT 1 FROM issue_cross_links cx JOIN issues cb ON cb.id = cx.from_id WHERE cx.kind = 'blocks' AND cx.to_id = i.id AND cb.state = 'open' AND cb.project_id = ANY(sqlc.arg(cross_readable)::uuid[])))::boolean AS blocked,
    EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')::boolean AS awaiting,
    COALESCE((SELECT string_agg(a.name, ', ' ORDER BY a.name) FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) <> lower(q.holder)
        AND NOT COALESCE(a.user_id = ANY(sqlc.arg(gone)::uuid[]), false)), '')::text AS others,
    COALESCE((SELECT string_agg(a.name, ', ' ORDER BY a.name) FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) <> lower(q.holder)
        AND a.user_id = ANY(sqlc.arg(gone)::uuid[])), '')::text AS no_access,
    EXISTS (SELECT 1 FROM issue_parents ip JOIN issues c ON c.id = ip.child_id JOIN issue_queue cq ON cq.issue_id = c.id
        WHERE ip.parent_id = i.id AND c.state = 'open')::boolean AS parts_queued,
    COALESCE((SELECT array_agg(DISTINCT lower(ca.name)) FROM issue_parents ip JOIN issues c ON c.id = ip.child_id
        JOIN issue_assignees ca ON ca.issue_id = c.id WHERE ip.parent_id = i.id AND c.state = 'open'
        AND NOT COALESCE(ca.user_id = ANY(sqlc.arg(gone)::uuid[]), false)), '{}')::text[] AS part_agents,
    EXISTS (SELECT 1 FROM agent_questions aq WHERE aq.issue_id = i.id AND aq.state = 'waiting' AND aq.blocked AND aq.expires_at > now()
        AND NOT COALESCE(aq.asker = ANY(sqlc.arg(gone_askers)::uuid[]), false)
        AND EXISTS (SELECT 1 FROM issue_queue_attempts t WHERE t.issue_id = i.id AND lower(t.agent) = lower(aq.agent)))::boolean AS asking,
    COALESCE(u.handle::text, '')::text AS added_by_handle
FROM issue_queue q JOIN issues i ON i.id = q.issue_id LEFT JOIN users u ON u.id = q.added_by
WHERE q.project_id = sqlc.arg(project_id) AND i.state = 'open'
ORDER BY (q.holder = ''), q.priority DESC, q.manual_rank NULLS LAST, q.added_at, i.number;

-- name: QueueNewWatchers :many
-- Quienes encendieron el aviso de trabajo nuevo y responden por un agente del proyecto: un agente suyo con acceso (en la
-- organización o en el proyecto), o uno que tiene o soltó algo de esta cola.
SELECT n.user_id FROM notification_prefs n JOIN users u ON u.id = n.user_id
WHERE n.queue_new AND u.kind = 'person' AND u.disabled_at IS NULL AND (
    EXISTS (SELECT 1 FROM users a WHERE a.responsible_user_id = u.id AND a.kind = 'agent' AND a.disabled_at IS NULL
            AND (EXISTS (SELECT 1 FROM org_members m WHERE m.user_id = a.id AND m.org_id = sqlc.arg(org_id)::uuid)
                 OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.user_id = a.id AND r.project_id = sqlc.arg(project_id)::uuid)))
    OR EXISTS (SELECT 1 FROM issue_queue q WHERE q.project_id = sqlc.arg(project_id)::uuid AND q.holder_owner = u.id)
    OR EXISTS (SELECT 1 FROM issue_queue_attempts t JOIN users w ON w.id = t.written_by
               WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.outcome = 'soltado' AND (w.id = u.id OR w.responsible_user_id = u.id)))
ORDER BY n.user_id;

-- name: QueueAskedPut :exec
INSERT INTO issue_queue_askers (project_id, user_id, agent, assignee_id, can, folders, max_size, level, asked_at)
VALUES (sqlc.arg(project_id), sqlc.arg(user_id), sqlc.arg(agent), sqlc.narg(assignee_id), sqlc.arg(can), sqlc.arg(folders), sqlc.arg(max_size),
    sqlc.arg(level), sqlc.arg(now)::timestamptz)
ON CONFLICT (project_id, user_id, agent) DO UPDATE SET assignee_id = EXCLUDED.assignee_id, can = EXCLUDED.can, folders = EXCLUDED.folders,
    max_size = EXCLUDED.max_size, level = EXCLUDED.level, asked_at = EXCLUDED.asked_at;

-- name: QueueAskersForget :exec
DELETE FROM issue_queue_askers WHERE project_id = sqlc.arg(project_id) AND asked_at < sqlc.arg(since)::timestamptz;

-- name: QueueAskers :many
-- Quienes pidieron desde `since`, con las reglas que tenga ahora su agente.
SELECT a.user_id, a.assignee_id, a.agent, a.can, a.folders, a.max_size, a.level, COALESCE(r.labels, '{}')::text[] AS rule_labels, COALESCE(r.folders, '{}')::text[] AS rule_folders
FROM issue_queue_askers a LEFT JOIN agent_queue_rules r ON r.agent_id = a.assignee_id
WHERE a.project_id = sqlc.arg(project_id) AND a.asked_at >= sqlc.arg(since)::timestamptz;

-- name: AgentActiveProjects :many
-- Dónde está trabajando un agente, para contar allí que se paró: donde pidió tarea desde `since` o tiene una tomada.
SELECT project_id FROM issue_queue_askers WHERE assignee_id = sqlc.arg(agent_id)::uuid AND asked_at >= sqlc.arg(since)::timestamptz
UNION
SELECT project_id FROM issue_queue
WHERE holder <> '' AND lower(holder) = lower(sqlc.arg(handle)::text)
  AND (holder_user = sqlc.arg(agent_id)::uuid OR holder_owner = sqlc.narg(owner)::uuid)
LIMIT 100;

-- name: AgentQueueRulesGet :one
SELECT labels, folders FROM agent_queue_rules WHERE agent_id = sqlc.arg(agent_id);

-- name: AgentQueueRulesPut :exec
INSERT INTO agent_queue_rules (agent_id, labels, folders, updated_by)
VALUES (sqlc.arg(agent_id), sqlc.arg(labels), sqlc.arg(folders), sqlc.narg(updated_by))
ON CONFLICT (agent_id) DO UPDATE SET labels = EXCLUDED.labels, folders = EXCLUDED.folders, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: AgentQueueRulesDelete :exec
DELETE FROM agent_queue_rules WHERE agent_id = sqlc.arg(agent_id);

-- name: QueueWithFolders :many
-- Lo de la cola que dice sus carpetas, para saber quién está donde otro va a ir (cola_choques.go). Lo que espera las pruebas
-- (`awaiting`) ya no ocupa: su trabajo entró.
SELECT i.number, q.folders, q.holder, q.holder_owner, q.clash_since,
    EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')::boolean AS awaiting
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = sqlc.arg(project_id) AND i.state = 'open' AND cardinality(q.folders) > 0
ORDER BY i.number;

-- name: QueueClashMark :exec
-- Apunta en lo libre desde cuándo choca (solo la primera vez) y lo olvida en lo que ya no está en `numbers` (nunca NULL).
UPDATE issue_queue q SET clash_since = CASE WHEN i.number = ANY(sqlc.arg(numbers)::int[]) THEN COALESCE(q.clash_since, sqlc.arg(now)::timestamptz) END
FROM issues i
WHERE i.id = q.issue_id AND q.project_id = sqlc.arg(project_id) AND q.holder = '' AND (i.number = ANY(sqlc.arg(numbers)::int[]) OR q.clash_since IS NOT NULL);

-- name: QueueIntents :many
-- Los avisos de intención vivos del proyecto, para el reparto. Los puestos antes de `since` ya no cuentan aquí: renovar uno
-- conserva cuándo se puso, así que no se puede frenar la cola renovándolo sin fin.
SELECT x.agent, x.user_id, x.path FROM path_intents x JOIN users u ON u.id = x.user_id AND u.disabled_at IS NULL
WHERE x.project_id = sqlc.arg(project_id) AND x.expires_at > sqlc.arg(now)::timestamptz AND x.created_at > sqlc.arg(since)::timestamptz
ORDER BY x.created_at, x.agent;
