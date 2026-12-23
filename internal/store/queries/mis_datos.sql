-- «Descargar tus datos» (internal/accounts/mis_datos.go). Cada consulta es una sección del archivo y devuelve su JSON, con
-- las claves que ve la persona. Ninguna selecciona secretos ni resúmenes: ni token_hash, ni secret_hash, ni claves privadas.
-- `proyecto_id` se cambia por «org/proyecto» (solo si la persona todavía puede leerlo) antes de escribir el archivo.
-- De un proyecto que ya no puede leer solo sale el texto marcado `solo_tuyo`: lo que escribió ella y nadie más ha tocado. Ante
-- la duda es falso. La marca no llega al archivo.

-- name: MisDatosCuenta :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS nombre_de_usuario, u.display_name AS nombre, u.email AS correo, u.bio AS sobre_ti, u.avatar_url AS avatar,
           u.company AS organizacion, u.location AS lugar, (SELECT '/avatar/' || a.hash FROM avatars a WHERE a.user_id = u.id) AS foto,
           u.profile_readme AS presentacion, u.profile_hidden AS perfil_oculto, u.created_at AS creada
    FROM users u WHERE u.id = sqlc.arg(user_id)::uuid
) t;

-- name: MisDatosDiseno :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.draft AS borrador, d.published AS publicado, d.previous AS anterior, d.updated_at AS cambiado
    FROM profile_designs d WHERE d.user_id = sqlc.arg(user_id)::uuid
) t;

-- name: MisDatosDisenoImagenes :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT i.src AS origen, i.content_type AS tipo, i.public AS publica, translate(encode(i.data, 'base64'), E'\n', '') AS base64
    FROM profile_design_images i WHERE i.user_id = sqlc.arg(user_id)::uuid ORDER BY i.src
) t;

-- name: MisDatosDisenoOrganizaciones :one
-- El de la página de las organizaciones de las que es dueña.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, d.draft AS borrador, d.published AS publicado, d.previous AS anterior, d.updated_at AS cambiado
    FROM org_designs d JOIN organizations o ON o.id = d.org_id
    JOIN org_members m ON m.org_id = d.org_id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner' ORDER BY o.slug
) t;

-- name: MisDatosDisenoImagenesOrganizaciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, i.src AS origen, i.content_type AS tipo, i.public AS publica, translate(encode(i.data, 'base64'), E'\n', '') AS base64
    FROM org_design_images i JOIN organizations o ON o.id = i.org_id
    JOIN org_members m ON m.org_id = i.org_id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner' ORDER BY o.slug, i.src
) t;

-- name: MisDatosCorreos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT a.email AS correo, a.verified_at AS demostrado FROM account_emails a WHERE a.user_id = sqlc.arg(user_id)::uuid ORDER BY a.email
) t;

-- name: MisDatosEntradas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT i.provider AS proveedor, i.subject AS identificador_alli, i.login AS usuario_alli, i.email AS correo, i.display_name AS nombre,
           i.avatar_url AS foto, i.created_at AS vinculada, i.last_login_at AS ultima_entrada
    FROM identities i WHERE i.user_id = sqlc.arg(user_id)::uuid ORDER BY i.created_at
) t;

-- name: MisDatosPasskeys :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT c.name AS nombre, c.created_at AS creada, c.last_used_at AS ultimo_uso
    FROM webauthn_credentials c WHERE c.user_id = sqlc.arg(user_id)::uuid ORDER BY c.created_at
) t;

-- name: MisDatosDosPasos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.confirmed_at AS activada FROM user_totp o WHERE o.user_id = sqlc.arg(user_id)::uuid
) t;

-- name: MisDatosSesiones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT s.created_at AS abierta, s.last_seen_at AS ultimo_uso, s.expires_at AS vence, s.user_agent AS navegador, s.ip
    FROM sessions s WHERE s.user_id = sqlc.arg(user_id)::uuid ORDER BY s.created_at
) t;

-- name: MisDatosDispositivos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.label AS dispositivo, d.first_ip AS primera_ip, d.last_ip AS ultima_ip, d.first_seen_at AS primera_vez, d.last_seen_at AS ultima_vez
    FROM known_devices d WHERE d.user_id = sqlc.arg(user_id)::uuid ORDER BY d.first_seen_at
) t;

-- name: MisDatosClientes :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS cuenta, c.client AS programa, c.version, c.seen_at AS ultima_vez
    FROM client_versions c JOIN users u ON u.id = c.user_id
    WHERE c.user_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY u.handle, c.client
) t;

-- name: MisDatosAceptaciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT a.version, a.via, a.ip, a.accepted_at AS cuando FROM terms_acceptances a WHERE a.user_id = sqlc.arg(user_id)::uuid ORDER BY a.accepted_at
) t;

-- name: MisDatosOrganizaciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, m.role AS rol, m.created_at AS desde,
           m.concealed AS oculta_en_su_pagina, m.on_profile AS en_tu_perfil,
           ARRAY(SELECT te.name FROM team_members tm JOIN teams te ON te.id = tm.team_id WHERE tm.user_id = m.user_id AND tm.org_id = o.id ORDER BY te.name) AS equipos,
           ARRAY(SELECT te.name || ' (' || j.status || ')' FROM team_join_requests j JOIN teams te ON te.id = j.team_id WHERE j.user_id = m.user_id AND j.org_id = o.id ORDER BY j.created_at) AS peticiones_de_equipo,
           ARRAY(SELECT d.duty FROM org_duties d WHERE d.org_id = o.id AND d.user_id = m.user_id ORDER BY d.duty) AS cargos
    FROM org_members m JOIN organizations o ON o.id = m.org_id WHERE m.user_id = sqlc.arg(user_id)::uuid ORDER BY o.slug
) t;

-- name: MisDatosAccesos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT r.project_id AS proyecto_id, r.role AS rol, r.created_at AS desde, r.expires_at AS caduca,
           (SELECT c.name FROM org_custom_roles c WHERE c.id = r.custom_role_id) AS rol_propio, NULL::text AS peticion, NULL::text AS nota,
           NULL::text AS organizacion
    FROM project_roles r WHERE r.user_id = sqlc.arg(user_id)::uuid
    UNION ALL
    SELECT a.project_id, a.role, a.created_at, NULL, NULL, a.status, a.note, NULL
    FROM project_access_requests a WHERE a.user_id = sqlc.arg(user_id)::uuid
    UNION ALL
    SELECT NULL, NULL, q.created_at, NULL, NULL, q.status, q.note, o.slug
    FROM org_access_requests q JOIN organizations o ON o.id = q.org_id WHERE q.user_id = sqlc.arg(user_id)::uuid
    ORDER BY desde
) t;

-- name: MisDatosBorradosProgramados :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.project_id AS proyecto_id, d.requested_at AS pedido, d.delete_at AS se_borra
    FROM project_deletions d WHERE d.requested_by = sqlc.arg(user_id)::uuid ORDER BY d.requested_at
) t;

-- name: MisDatosAgentes :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS nombre_de_usuario, u.display_name AS nombre, u.bio AS descripcion, u.declared_model AS modelo,
           u.created_at AS creado, u.disabled_at AS desactivado
    FROM users u WHERE u.kind = 'agent' AND u.responsible_user_id = sqlc.arg(user_id)::uuid ORDER BY u.handle
) t;

-- name: MisDatosTokens :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS de, k.name AS nombre, k.prefix AS empieza_por, k.permissions AS permisos, k.created_at AS creado,
           k.expires_at AS vence, k.last_used_at AS ultimo_uso, k.last_used_ip AS ultima_ip, k.revoked_at AS revocado,
           ARRAY(SELECT o.slug FROM api_token_org_cuts c JOIN organizations o ON o.id = c.org_id WHERE c.token_id = k.id ORDER BY o.slug) AS anulado_en
    FROM api_tokens k JOIN users u ON u.id = k.user_id
    WHERE k.user_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY k.created_at
) t;

-- name: MisDatosRunners :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT r.name AS nombre, r.machine_os AS sistema, r.created_at AS creado, r.last_seen_at AS ultimo_contacto, r.last_seen_ip AS ultima_ip,
           r.revoked_at AS revocado
    FROM runners r WHERE r.owner_user_id = sqlc.arg(user_id)::uuid ORDER BY r.created_at
) t;

-- name: MisDatosAplicaciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT a.name AS nombre, a.client_id, a.description AS descripcion, a.homepage_url AS web, a.redirect_uris, a.scopes AS alcances, a.created_at AS creada
    FROM oauth_apps a WHERE a.owner_user_id = sqlc.arg(user_id)::uuid ORDER BY a.created_at
) t;

-- name: MisDatosAutorizaciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS de, a.name AS aplicacion, g.scopes AS alcances, g.created_at AS autorizada, g.revoked_at AS revocada,
           ARRAY(SELECT o.slug FROM oauth_grant_org_cuts c JOIN organizations o ON o.id = c.org_id WHERE c.grant_id = g.id ORDER BY o.slug) AS anulada_en
    FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id JOIN users u ON u.id = g.user_id
    WHERE g.user_id = ANY(sqlc.arg(ids)::uuid[])
    UNION ALL
    SELECT u.handle, a.name, i.scopes, i.created_at, NULL::timestamptz, '{}'::text[]
    FROM app_installations i JOIN oauth_apps a ON a.id = i.app_id JOIN users u ON u.id = i.user_id
    WHERE i.user_id = ANY(sqlc.arg(ids)::uuid[])
    ORDER BY autorizada
) t;

-- name: MisDatosAvisos :one
-- Sale también de quien nunca tocó sus ajustes de avisos: si no, faltarían sus agentes silenciados.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT p.email AS correo_de_avisos, p.email_immediate AS correo_inmediato, p.digest AS resumen, p.daily_summary AS correo_de_hoy, p.summary_weekly AS correo_de_hoy_semanal, p.summary_sent_at AS ultimo_resumen_de_hoy, p.summary_hour AS hora_del_resumen, p.summary_timezone AS zona_del_resumen, p.summary_projects AS proyectos_del_resumen, p.queue_new AS aviso_de_trabajo_nuevo_en_la_cola, p.affects_outside AS aviso_de_propuestas_que_me_afectan,
           coalesce(p.email_off_kinds, '{}') AS sin_correo_para,
           ARRAY(SELECT m.agent FROM muted_agents m WHERE m.user_id = u.id ORDER BY m.agent) AS agentes_silenciados
    FROM users u LEFT JOIN notification_prefs p ON p.user_id = u.id WHERE u.id = sqlc.arg(user_id)::uuid
) t;

-- name: MisDatosTelefonos :one
-- Sin la dirección de envío ni las claves: quien las tenga puede mandar avisos a ese navegador.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.name AS dispositivo, d.tz AS zona_horaria, d.created_at AS activado, d.broken AS algo_roto, d.review AS revisiones,
           d.mentions AS menciones, d.questions AS preguntas, d.agent_stuck AS agentes_atascados, d.swarm_stall AS enjambre_atascado,
           d.limits AS topes, d.agent_idle AS agentes_parados, d.queue_drained AS cola_sin_tareas, d.show_text AS con_texto, d.quiet_from AS silencio_desde_min, d.quiet_to AS silencio_hasta_min
    FROM push_devices d WHERE d.user_id = sqlc.arg(user_id)::uuid ORDER BY d.created_at
) t;

-- name: MisDatosSuscripciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT s.project_id AS proyecto_id, s.level AS nivel, s.updated_at AS desde
    FROM project_subscriptions s WHERE s.user_id = sqlc.arg(user_id)::uuid ORDER BY s.updated_at
) t;

-- name: MisDatosEstrellas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT s.project_id AS proyecto_id, s.created_at AS cuando FROM stars s WHERE s.user_id = sqlc.arg(user_id)::uuid ORDER BY s.created_at
) t;

-- name: MisDatosSigues :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT coalesce(u.handle, o.slug) AS nombre, f.created_at AS desde, f.announcements AS avisa_de_anuncios
    FROM follows f LEFT JOIN users u ON u.id = f.followee_user_id LEFT JOIN organizations o ON o.id = f.followee_org_id
    WHERE f.follower_id = sqlc.arg(user_id)::uuid ORDER BY f.created_at
) t;

-- name: MisDatosBloqueos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT u.handle AS nombre, b.created_at AS desde FROM user_blocks b JOIN users u ON u.id = b.blocked_id
    WHERE b.blocker_id = sqlc.arg(user_id)::uuid ORDER BY b.created_at
) t;

-- name: MisDatosListas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT l.name AS nombre, l.description AS descripcion, l.is_public AS publica, l.created_at AS creada
    FROM project_lists l WHERE l.user_id = sqlc.arg(user_id)::uuid ORDER BY l.created_at
) t;

-- name: MisDatosPerfil :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT l.label AS etiqueta, l.url FROM profile_links l WHERE l.user_id = sqlc.arg(user_id)::uuid ORDER BY l.position
) t;

-- name: MisDatosFijados :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT p.project_id AS proyecto_id, p.position AS posicion, p.created_at AS desde
    FROM profile_pins p WHERE p.owner_user_id = sqlc.arg(user_id)::uuid ORDER BY p.position
) t;

-- name: MisDatosConversacionesSeguidas :one
-- Los issues y las discusiones que se siguen o se silenciaron, también los que se siguieron solos (autor, comentario, mención).
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT s.project_id AS proyecto_id, s.subject_kind AS en, s.subject_key AS numero,
           (CASE s.state WHEN 'muted' THEN 'silenciada' ELSE 'la sigues' END)::text AS nivel, s.reason AS por, s.created_at AS desde
    FROM conv_subscriptions s WHERE s.user_id = ANY(sqlc.arg(ids)::uuid[])
      AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = s.project_id AND q.quarantined_at IS NOT NULL)
    ORDER BY s.created_at, s.project_id, s.subject_kind, s.subject_key
) t;

-- name: MisDatosEstado :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT s.message AS mensaje, s.availability AS disponibilidad, s.updated_at AS desde FROM profile_status s WHERE s.user_id = sqlc.arg(user_id)::uuid
) t;

-- name: MisDatosRespuestas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT r.title AS titulo, r.body AS texto, r.created_at AS creada FROM saved_replies r WHERE r.user_id = sqlc.arg(user_id)::uuid ORDER BY r.created_at
) t;

-- name: MisDatosVistasDeTablero :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, b.number AS tablero, v.name AS nombre, v.layout AS tipo, v.config AS configuracion,
           v.created_at AS creada,
           EXISTS (SELECT 1 FROM board_view_defaults d
                   WHERE d.board_id = v.board_id AND d.user_id = v.user_id AND d.view_id = v.id) AS por_omision
    FROM board_user_views v JOIN boards b ON b.id = v.board_id JOIN organizations o ON o.id = b.org_id
    WHERE v.user_id = sqlc.arg(user_id)::uuid ORDER BY v.created_at
) t;

-- name: MisDatosFiltros :one
-- Solo los propios: los compartidos son del proyecto, que quizá ya no lee.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT f.name AS nombre, f.search AS busqueda, f.project_id AS proyecto_id, f.created_at AS creado,
           EXISTS (SELECT 1 FROM issue_filter_alerts a WHERE a.filter_id = f.id AND a.user_id = f.owner_id) AS con_aviso
    FROM issue_filters f WHERE f.owner_id = sqlc.arg(user_id)::uuid ORDER BY f.created_at
) t;

-- name: MisDatosComentarios :one
-- Incluye descripciones de issues, propuestas y discusiones: en jighub son comentarios.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT c.project_id AS proyecto_id, c.author_name AS autor, c.subject_kind AS en, c.subject_key AS numero, c.role AS tipo,
           c.body AS texto, c.anchor_path AS archivo, c.anchor_start AS linea_desde, c.anchor_line AS linea, c.created_at AS escrito, c.edited_at AS editado,
           c.deleted_at AS borrado,
           (
               -- Sin ediciones; o un comentario (su autor no cambia al editarlo) con historial y sin ediciones ajenas. Una
               -- descripción editada pasa a nombre de quien la editó y puede llevar texto de otra persona: no sale.
               (c.edited_at IS NULL OR (c.role = 'comment' AND EXISTS (SELECT 1 FROM conv_revisions r WHERE r.comment_id = c.id)))
               AND NOT EXISTS (SELECT 1 FROM conv_revisions r WHERE r.comment_id = c.id AND r.action = 'edit'
                   AND r.by_name NOT IN (SELECT m.handle FROM users m WHERE m.id = ANY(sqlc.arg(ids)::uuid[])))
               -- El traslado de un issue no lleva el historial de ediciones.
               AND NOT (c.subject_kind = 'issue' AND (c.role = 'description' OR c.edited_at IS NOT NULL) AND EXISTS (
                   SELECT 1 FROM issue_transfers t WHERE t.to_project_id = c.project_id AND t.to_number::text = c.subject_key))
               -- Un issue abierto desde la discusión o el borrador de tablero de otra persona nace con su texto.
               AND NOT (c.subject_kind = 'issue' AND c.role = 'description' AND (
                   EXISTS (SELECT 1 FROM discussions d WHERE d.project_id = c.project_id AND d.converted_issue::text = c.subject_key
                       AND (d.author_id IS NULL OR NOT d.author_id = ANY(sqlc.arg(ids)::uuid[])))
                   OR EXISTS (SELECT 1 FROM board_items b JOIN issues i ON i.project_id = b.project_id AND i.number = b.issue_number
                       WHERE b.project_id = c.project_id AND b.issue_number::text = c.subject_key AND b.added_at < i.created_at
                       AND b.added_by NOT IN (SELECT m.handle FROM users m WHERE m.id = ANY(sqlc.arg(ids)::uuid[])))))
           ) AS solo_tuyo
    FROM conv_comments c WHERE c.author_id = ANY(sqlc.arg(ids)::uuid[]) AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = c.project_id AND q.quarantined_at IS NOT NULL) ORDER BY c.created_at
) t;

-- name: MisDatosIssues :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT i.project_id AS proyecto_id, i.number AS numero, i.author_name AS autor, i.title AS titulo, i.state AS estado, i.created_at AS creado
    FROM issues i WHERE i.author_id = ANY(sqlc.arg(ids)::uuid[]) AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = i.project_id AND q.quarantined_at IS NOT NULL) ORDER BY i.created_at
) t;

-- name: MisDatosPropuestas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT p.project_id AS proyecto_id, p.number AS numero, p.author_name AS autor, p.title AS titulo, p.state AS estado, p.created_at AS creada
    FROM proposals p WHERE p.author_id = ANY(sqlc.arg(ids)::uuid[]) AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = p.project_id AND q.quarantined_at IS NOT NULL) ORDER BY p.created_at
) t;

-- name: MisDatosDiscusiones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT d.project_id AS proyecto_id, d.number AS numero, d.author_name AS autor, d.title AS titulo, d.state AS estado, d.created_at AS creada,
           ARRAY(SELECT o.label FROM discussion_poll_options o WHERE o.discussion_id = d.id ORDER BY o.position) AS opciones_de_tu_encuesta,
           d.poll_closes_at AS cierre_de_tu_encuesta,
           true AS solo_tuyo -- el título de una discusión no se puede editar
    FROM discussions d WHERE d.author_id = ANY(sqlc.arg(ids)::uuid[]) AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = d.project_id AND q.quarantined_at IS NOT NULL) ORDER BY d.created_at
) t;

-- name: MisDatosRevisiones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT r.project_id AS proyecto_id, r.tx AS cambio, r.reviewer_name AS autor, r.state AS veredicto, r.body AS texto, r.created_at AS cuando, r.withdrawn_at AS retirada, true AS solo_tuyo
    FROM land_reviews r WHERE r.reviewer_id = ANY(sqlc.arg(ids)::uuid[]) AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = r.project_id AND q.quarantined_at IS NOT NULL) ORDER BY r.created_at
) t;

-- name: MisDatosVeredictos :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT v.project_id AS proyecto_id, p.number AS propuesta, v.rev AS version, v.verdict AS veredicto, v.created_at AS cuando, true AS solo_tuyo
    FROM proposal_verdicts v JOIN proposals p ON p.id = v.proposal_id WHERE v.reviewer_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY v.created_at
) t;

-- name: MisDatosNotasDeIncidente :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT n.project_id AS proyecto_id, COALESCE(NULLIF(n.trunk, ''), 'principal') AS tronco, n.incident_id AS incidente, n.body AS texto, n.created_at AS cuando, true AS solo_tuyo
    FROM incident_notes n WHERE n.author_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY n.created_at
) t;

-- name: MisDatosInformesDeTablero :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT o.slug AS organizacion, b.number AS tablero, s.status AS estado, s.body AS texto, s.created_at AS cuando, true AS solo_tuyo
    FROM board_status_updates s JOIN boards b ON b.id = s.board_id JOIN organizations o ON o.id = b.org_id
    WHERE s.author_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY s.created_at
) t;

-- name: MisDatosDespliegues :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT e.project_id AS proyecto_id, d.tx AS cambio, e.state AS estado,
           (CASE WHEN e.note = '' AND e.actor_id = d.requested_by_id AND e.state IN ('pedido', 'autorizado') THEN d.note ELSE e.note END) AS texto,
           e.created_at AS cuando, true AS solo_tuyo
    FROM deployment_events e JOIN deployments d ON d.id = e.deployment_id AND d.project_id = e.project_id
    WHERE e.actor_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY e.created_at, e.id
) t;

-- name: MisDatosReportes :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    -- sobre es la clase de lo reportado: el nombre de lo reportado puede ser de otra persona y no sale.
    SELECT r.target_kind AS sobre, r.reason AS motivo, r.detail AS detalle, r.state AS estado, r.created_at AS cuando
    FROM reports r WHERE r.reporter_id = sqlc.arg(user_id)::uuid ORDER BY r.created_at
) t;

-- name: MisDatosRetiradas :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    -- En lo retirado de una organización la apelación la pudo escribir otra persona dueña: solo sale si es suya.
    SELECT d.kind AS clase, d.reason AS motivo, d.created_at AS desde, d.restored_at AS restaurado,
           (CASE WHEN d.organization_id IS NULL OR d.appealed_by = sqlc.arg(user_id)::uuid THEN d.appeal ELSE '' END) AS apelacion,
           d.appealed_at AS apelado, d.outcome AS resultado, d.outcome_note AS respuesta
    FROM takedowns d WHERE d.user_id = sqlc.arg(user_id)::uuid OR d.author_id = sqlc.arg(user_id)::uuid ORDER BY d.created_at
) t;

-- name: MisDatosSanciones :one
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT s.project_id AS proyecto_id, s.level AS nivel, s.note AS nota, s.created_at AS desde, s.expires_at AS vence, s.lifted_at AS levantada,
           ARRAY(SELECT a.body FROM appeals a WHERE a.sanction_id = s.id ORDER BY a.created_at) AS apelaciones
    FROM sanctions s WHERE s.user_id = sqlc.arg(user_id)::uuid ORDER BY s.created_at
) t;

-- name: MisDatosActividad :one
-- Solo qué, cuándo y desde dónde: el recurso y el detalle de cada entrada pueden nombrar a otras personas.
SELECT coalesce(jsonb_agg(t), '[]'::jsonb)::jsonb AS datos FROM (
    SELECT e.at AS cuando, e.action AS accion, e.result AS resultado, e.ip
    FROM audit_events e WHERE e.actor_id = ANY(sqlc.arg(ids)::uuid[]) ORDER BY e.at DESC LIMIT 5000
) t;

-- name: MisProyectos :many
-- Los de las organizaciones donde es dueña y los que tienen su acceso directo como dueña.
SELECT sqlc.embed(p), o.slug AS org_slug FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner')
   OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = p.id AND r.user_id = sqlc.arg(user_id)::uuid AND r.role = 'owner')
ORDER BY o.slug, p.slug;

-- name: ProyectosPorID :many
SELECT sqlc.embed(p), o.slug AS org_slug FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.id = ANY(sqlc.arg(ids)::uuid[]);
