-- «Descargar tus datos» (internal/accounts/mis_datos.go), continuación de mis_datos.sql, con sus mismas reglas: cada consulta
-- es una sección; `proyecto_id` se cambia por «org/proyecto» y, si la persona ya no lo puede leer, se quitan los textos sin la
-- marca `solo_tuyo`.

-- name: MisDatosWiki :one
-- El texto de cada versión es un comentario de la conversación y sale allí; aquí, qué páginas guardó y cuándo. El título y la
-- nota de una versión pueden venir de la anterior: no llevan `solo_tuyo`.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT w.project_id AS proyecto_id, w.title AS titulo, w.note AS nota, w.rev AS version, w.created_at AS cuando
    FROM wiki_revisions w WHERE w.author_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = w.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY w.created_at
) t;

-- name: MisDatosImagenesDeWiki :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT i.project_id AS proyecto_id, i.name AS nombre, i.mime AS tipo, octet_length(i.data) AS bytes, i.uploaded_at AS subida
    FROM wiki_images i WHERE i.uploaded_by = ANY(sqlc.arg(ids)::uuid[])
      AND i.quarantined_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = i.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY i.uploaded_at
) t;

-- name: MisDatosReacciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT c.project_id AS proyecto_id, c.subject_kind AS en, c.subject_key AS numero, r.emoji AS reaccion, r.created_at AS cuando
    FROM conv_reactions r JOIN conv_comments c ON c.id = r.comment_id
    WHERE r.user_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = c.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY r.created_at
) t;

-- name: MisDatosVotos :one
-- Votos de discusiones y de sus encuestas. El texto de la opción lo escribió quien abrió la discusión.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.project_id AS proyecto_id, d.number AS discusion, 'voto'::text AS tipo, ''::text AS texto, v.created_at AS cuando
    FROM discussion_votes v JOIN discussions d ON d.id = v.discussion_id
    WHERE v.user_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = d.project_id AND q.quarantined_at IS NOT NULL)
    UNION ALL
    SELECT d.project_id, d.number, 'encuesta', o.label, p.created_at
    FROM discussion_poll_votes p JOIN discussions d ON d.id = p.discussion_id JOIN discussion_poll_options o ON o.id = p.option_id
    WHERE p.user_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = d.project_id AND q.quarantined_at IS NOT NULL)
    UNION ALL
    SELECT d.project_id, d.number, 'encuesta', o.label, k.created_at
    FROM discussion_poll_picks k JOIN discussions d ON d.id = k.discussion_id JOIN discussion_poll_options o ON o.id = k.option_id
    WHERE k.user_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = d.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY cuando
) t;

-- name: MisDatosInvitaciones :one
-- Las que le mandaron por nombre.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, (CASE WHEN i.project_id IS NULL THEN 'organización' ELSE 'proyecto' END)::text AS tipo,
           i.role AS rol, i.outcome AS resultado, i.created_at AS recibida
    FROM org_member_invites i JOIN organizations o ON o.id = i.org_id
    WHERE i.user_id = sqlc.arg(user_id)::uuid ORDER BY i.created_at
) t;

-- name: MisDatosEnlacesUsados :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, u.used_at AS cuando
    FROM org_invitation_uses u JOIN organizations o ON o.id = u.org_id
    WHERE u.user_id = sqlc.arg(user_id)::uuid ORDER BY u.used_at
) t;

-- name: MisDatosAsignaciones :one
-- Issues y propuestas donde figura como responsable, y revisiones de propuestas que le pidieron.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT i.project_id AS proyecto_id, 'issue'::text AS en, i.number AS numero, a.assigned_at AS cuando
    FROM issue_assignees a JOIN issues i ON i.id = a.issue_id WHERE a.user_id = ANY(sqlc.arg(ids)::uuid[])
    UNION ALL
    SELECT p.project_id, 'propuesta', p.number, p.assigned_at
    FROM proposal_assignees p WHERE p.user_id = ANY(sqlc.arg(ids)::uuid[])
    UNION ALL
    SELECT r.project_id, 'revisión pedida', r.number, r.created_at
    FROM proposal_review_requests r WHERE r.user_id = ANY(sqlc.arg(ids)::uuid[])
    ORDER BY cuando
) t;

-- name: MisDatosImagenesDeIssues :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT i.project_id AS proyecto_id, i.mime AS tipo, octet_length(i.data) AS bytes, i.created_at AS subida
    FROM issue_images i WHERE i.uploader_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY i.created_at
) t;

-- name: MisDatosDejadoEnPedidos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT f.project_id AS proyecto_id, f.issue_number AS issue, f.change_tx AS cambio, f.name AS nombre, f.rev AS version,
           f.bytes, f.created_at AS subida, f.removed_at AS quitada
    FROM request_files f WHERE f.created_by = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = f.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY f.created_at
) t;

-- name: MisDatosPruebasDePedidos :one
-- Las que escribieron ella o sus agentes. De las capturas, solo el pie: los archivos son de quien los dejó.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT f.project_id AS proyecto_id, f.issue_number AS issue, f.change_tx AS cambio, f.rev AS version, f.what AS texto,
           f.try_url AS enlace, ARRAY(SELECT x->>'caption' FROM jsonb_array_elements(f.shots) x) AS pies, f.changes AS cambios,
           f.created_at AS escrita, f.removed_at AS quitada, true AS solo_tuyo
    FROM request_proofs f WHERE f.created_by = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = f.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY f.created_at
) t;

-- name: MisDatosTemas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT f.topic AS tema, f.created_at AS desde FROM topic_follows f WHERE f.user_id = sqlc.arg(user_id)::uuid ORDER BY f.created_at
) t;

-- name: MisDatosPoliticasDeCI :one
-- Las que creó y las que actúan como uno de sus agentes, con las organizaciones que se las anularon.
SELECT coalesce(jsonb_agg(jsonb_strip_nulls(to_jsonb(t))), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS agente, p.name AS politica, o.slug AS organizacion, p.project_id AS proyecto_id, p.permissions AS permisos,
           p.enabled AS activa, p.created_at AS creada, p.expires_at AS caduca,
           ARRAY(SELECT g.slug FROM trust_policy_org_cuts c JOIN organizations g ON g.id = c.org_id WHERE c.policy_id = p.id ORDER BY g.slug) AS anulada_en
    FROM trust_policies p JOIN users u ON u.id = p.agent_id JOIN organizations o ON o.id = p.org_id
    WHERE p.created_by = ANY(sqlc.arg(ids)::uuid[]) OR p.agent_id = ANY(sqlc.arg(ids)::uuid[])
    ORDER BY p.created_at
) t;

-- name: MisDatosCuentasTraidas :one
-- Sin el token que dio para traerlas.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, a.provider AS proveedor, a.server AS servidor, a.account AS cuenta, a.state AS situacion,
           a.created_at AS pedida
    FROM account_imports a JOIN organizations o ON o.id = a.org_id
    WHERE a.requested_by = sqlc.arg(user_id)::uuid ORDER BY a.created_at
) t;

-- name: MisDatosPreguntasDeAgentes :one
-- Las que hicieron ella o sus agentes. La respuesta, solo si la escribió ella (un agente no responde).
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT q.project_id AS proyecto_id, q.agent AS agente, q.question AS texto, q.options AS opciones, q.path AS archivo,
           q.fallback AS si_nadie_contesta,
           CASE WHEN q.state = 'waiting' AND q.expires_at <= now() THEN 'expired' ELSE q.state END AS estado,
           q.created_at AS preguntada, q.closed_at AS cerrada,
           CASE WHEN q.answered_by = ANY(sqlc.arg(ids)::uuid[]) THEN q.answer END AS respuesta, true AS solo_tuyo
    FROM agent_questions q WHERE q.asker = ANY(sqlc.arg(ids)::uuid[])
        AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = q.project_id AND p.quarantined_at IS NOT NULL) ORDER BY q.created_at
) t;

-- name: MisDatosRespuestasAAgentes :one
-- Lo que contestó a preguntas de otros: su respuesta, no la pregunta. Si empieza por una de las opciones, lleva texto de quien
-- preguntó: no es solo suya.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT q.project_id AS proyecto_id, q.answer AS texto, q.closed_at AS cuando,
           NOT (split_part(q.answer, E'\n', 1) = ANY(q.options)) AS solo_tuyo
    FROM agent_questions q WHERE q.answered_by = ANY(sqlc.arg(ids)::uuid[])
        AND (q.asker IS NULL OR NOT (q.asker = ANY(sqlc.arg(ids)::uuid[])))
        AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = q.project_id AND p.quarantined_at IS NOT NULL) ORDER BY q.closed_at
) t;

-- name: MisDatosNotasParaAgentes :one
-- Las notas que dejaron ella y sus agentes, y los motivos con que retiraron las de otros (esas no son solo suyas).
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT n.project_id AS proyecto_id,
           CASE WHEN n.author = ANY(sqlc.arg(ids)::uuid[]) THEN n.path END AS ruta,
           CASE WHEN n.author = ANY(sqlc.arg(ids)::uuid[]) THEN n.body END AS texto,
           CASE WHEN n.author = ANY(sqlc.arg(ids)::uuid[]) THEN n.agent END AS agente,
           CASE WHEN n.obsolete_by = ANY(sqlc.arg(ids)::uuid[]) THEN n.obsolete_why END AS motivo_de_retirada,
           n.created_at AS creada, n.expires_at AS caduca, n.obsolete_at AS retirada,
           coalesce(n.author = ANY(sqlc.arg(ids)::uuid[]), false) AS solo_tuyo
    FROM swarm_notes n
    WHERE (n.author = ANY(sqlc.arg(ids)::uuid[]) OR n.obsolete_by = ANY(sqlc.arg(ids)::uuid[]))
        AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = n.project_id AND p.quarantined_at IS NOT NULL) ORDER BY n.created_at
) t;

-- name: MisDatosRecados :one
-- Los recados que ella mandó, y los que recibieron sus agentes (esos con texto de quien los mandó: no son solo suyos).
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT e.project_id AS proyecto_id, e.agent AS agente, e.body AS texto, e.created_at AS mandado, e.expires_at AS caduca,
           e.read_at AS leido, coalesce(e.author = ANY(sqlc.arg(ids)::uuid[]), false) AS solo_tuyo
    FROM agent_errands e
    WHERE (e.author = ANY(sqlc.arg(ids)::uuid[]) OR e.account = ANY(sqlc.arg(ids)::uuid[]))
        AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = e.project_id AND p.quarantined_at IS NOT NULL) ORDER BY e.created_at
) t;

-- name: MisDatosAvance :one
-- La línea de en qué iban ella y sus agentes, mientras no haya caducado y borrado.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT a.project_id AS proyecto_id, a.agent AS agente, a.line AS texto, a.stuck AS atascado, a.said_at AS dicho,
           a.expires_at AS caduca
    FROM agent_progress a
    WHERE a.account = ANY(sqlc.arg(ids)::uuid[])
        AND NOT EXISTS (SELECT 1 FROM projects p WHERE p.id = a.project_id AND p.quarantined_at IS NOT NULL) ORDER BY a.said_at
) t;

-- name: MisDatosGastoDeTokens :one
-- Lo que mandaron ella y sus agentes: cifras y los nombres cortos de modelo, clave y tarea que ellos pusieron.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT g.project_id AS proyecto_id, u.handle AS de, g.day AS dia, g.model AS modelo, g.key AS clave, g.task AS tarea,
           g.change_tx AS cambio, g.proposal AS propuesta, g.input_tokens AS entrada, g.output_tokens AS salida,
           g.cache_read_tokens AS cache_leida, g.cache_write_tokens AS cache_escrita, g.updated_at AS enviado
    FROM agent_token_usage g JOIN users u ON u.id = g.account_id
    WHERE g.account_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = g.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY g.day, g.project_id, g.account_id, g.key
) t;

-- name: MisDatosIntentosDeCola :one
-- Las notas (también las de relevo) que escribieron ella o sus agentes al soltar un issue de la cola, o al quitárselo a un agente. Lo que caducó sin
-- nota no lo escribió nadie.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT a.project_id AS proyecto_id, i.number AS numero, a.agent AS agente, a.outcome AS resultado, a.tried AS intentado,
           a.why AS motivo, a.relay AS relevo, a.remaining AS falta, a.jig_where AS donde, a.taken_at AS tomado, a.ended_at AS cuando, (a.erased_at IS NOT NULL) AS borrado, true AS solo_tuyo
    FROM issue_queue_attempts a JOIN issues i ON i.id = a.issue_id
    WHERE a.written_by = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = a.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY a.id
) t;

-- name: MisDatosTareasTerminadas :one
-- Las tareas de la cola que ella o sus agentes tenían tomadas al cerrarse, con el nombre del agente con que las llevaban.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.project_id AS proyecto_id, i.number AS numero, u.handle AS de, d.holder AS agente, d.added_at AS puesta,
           d.taken_at AS tomada, d.done_at AS terminada, true AS solo_tuyo
    FROM issue_queue_done d JOIN issues i ON i.id = d.issue_id JOIN users u ON u.id = d.holder_user
    WHERE d.holder_user = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = d.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY d.id
) t;

-- name: MisDatosTareasPedidas :one
-- Las tareas que pidieron y siguen esperando que alguien las apruebe (la marca guarda la cuenta para avisarle).
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT m.project_id AS proyecto_id, u.handle AS de, m.task AS tarea, m.tx AS cambio, m.at AS cuando
    FROM task_marks m JOIN users u ON m.kind = 'pide:' || u.id::text
    WHERE u.id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = m.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY m.at
) t;

-- name: MisDatosTitulosDeCapitulo :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT c.project_id AS proyecto_id, c.first_tx AS desde, c.title_es AS titulo, c.title_en AS titulo_en, c.updated_at AS cuando
    FROM chapter_titles c WHERE c.written_by = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = c.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY c.updated_at
) t;
