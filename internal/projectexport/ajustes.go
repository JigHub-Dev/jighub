package projectexport

// `ajustes.json`: cómo está configurado el proyecto, para montarlo igual en otro sitio. Sin miembros, secretos ni webhooks
// (Never): de cada cosa van solo las columnas que se nombran aquí.

import (
	"context"
	"encoding/json"

	"jighub/internal/rls"
)

// SettingsName es el archivo de los ajustes dentro del zip.
const SettingsName = "ajustes.json"

const settingsQuery = `SELECT jsonb_build_object(
	'proyecto', jsonb_build_object('nombre', p.name, 'direccion', p.slug, 'descripcion', p.description, 'visibilidad', p.visibility,
		'temas', p.topics, 'web', p.homepage, 'en_el_directorio', p.listed, 'creado', p.created_at, 'archivado', p.archived_at,
		'secciones', jsonb_build_object('issues', NOT p.issues_off, 'wiki', NOT p.wiki_off, 'discusiones', p.discussions_on,
			'wiki_solo_lectura', p.wiki_read_only, 'discusiones_solo_lectura', p.discussions_read_only)),
	'reglas', (SELECT jsonb_build_object('pide_revision', r.require_review, 'dias_maximos_de_un_token', r.max_token_days)
		FROM project_rules r WHERE r.project_id = p.id),
	'interaccion', (SELECT jsonb_build_object('quien_propone', i.proposals_who, 'pide_issue_aceptado', i.requires_accepted_issue,
		'discusiones_de_fuera', i.discussions_non_members, 'comentarios_de_fuera', i.comments_non_members,
		'issues_abiertos_a_la_vez', i.open_issues_max, 'propuestas_abiertas_a_la_vez', i.open_proposals_max,
		'discusiones_abiertas_a_la_vez', i.open_discussions_max,
		'apartar_tareas', i.claims_enabled, 'dias_de_una_tarea_apartada', i.claims_days, 'tareas_apartadas_por_persona', i.claims_max)
		FROM project_interaction i WHERE i.project_id = p.id),
	'limite_de_interaccion', (SELECT jsonb_build_object('quien', l.kind, 'dias_de_recien_llegado', l.new_days, 'motivo', l.reason, 'hasta', l.expires_at)
		FROM interaction_limits l WHERE l.project_id = p.id AND l.lifted_at IS NULL AND l.expires_at > now() ORDER BY l.created_at DESC LIMIT 1),
	'retiene_la_primera_contribucion', EXISTS (SELECT 1 FROM first_contribution_holds h WHERE h.project_id = p.id),
	'propuestas', (SELECT jsonb_build_object('avisa_sin_movimiento', s.stale_enabled, 'dias_sin_movimiento', s.stale_days,
		'dias_para_cerrar', s.stale_close_days, 'exige_conversaciones_resueltas', s.require_resolved, 'exige_revision', s.review_required,
		'retira_el_visto_bueno_al_cambiar', s.review_dismiss_on_push, 'vistos_buenos_minimos', s.review_min,
		'pide_revision_a_responsables', s.review_ask_owners, 'recordar_revision_a_los_dias', s.review_reminder_days, 'etiquetas_por_ruta', s.label_rules)
		FROM proposal_settings s WHERE s.project_id = p.id),
	'troncos', (SELECT jsonb_build_object('por_responsable', t.per_owner,
		'proposito_de_principal', t.principal_purpose, 'marcadores_protegidos', t.protected_markers)
		FROM trunk_settings t WHERE t.project_id = p.id),
	'congelaciones_semanales', COALESCE((SELECT jsonb_agg(jsonb_build_object('tronco', f.trunk, 'desde', f.starts_at, 'hasta', f.ends_at, 'motivo', f.reason) ORDER BY f.starts_at)
		FROM freeze_windows f WHERE f.project_id = p.id AND f.repeat_weekly AND f.cancelled_at IS NULL AND NOT f.jig_removing), '[]'::jsonb),
	'cola_de_agentes', (SELECT jsonb_build_object('horas_de_plazo', q.lease_hours, 'por_agente', q.per_agent, 'por_responsable', q.per_owner,
		'por_proyecto', q.per_project, 'en_cola_como_mucho', q.max_queued, 'intentos', q.max_tries, 'esperar_por_choque', q.clash_wait)
		FROM issue_queue_settings q WHERE q.project_id = p.id),
	'cortacircuitos_de_la_cola', (SELECT jsonb_build_object('cambios_revertidos', k.reverts, 'en_horas', k.hours)
		FROM queue_breakers k WHERE k.project_id = p.id),
	'preguntas_de_agentes', (SELECT jsonb_build_object('horas_de_plazo', a.ttl_hours, 'por_agente', a.per_agent, 'por_responsable', a.per_owner,
		'por_proyecto', a.per_project, 'por_responsable_al_dia', a.per_day_owner)
		FROM agent_question_settings a WHERE a.project_id = p.id),
	'retencion_de_tareas', (SELECT jsonb_build_object('dias_de_ejecuciones', t.run_days, 'dias_de_archivos', t.file_days)
		FROM task_retention t WHERE t.project_id = p.id),
	'presupuesto_de_tokens', COALESCE((SELECT jsonb_agg(jsonb_build_object('agente', u.handle, 'periodo', b.period, 'tokens', b.tokens,
		'avisa_al_por_ciento', b.warn_percent) ORDER BY u.handle NULLS FIRST, b.period)
		FROM token_budgets b LEFT JOIN users u ON u.id = b.account_id
		WHERE b.project_id = p.id AND (b.account_id IS NULL OR (u.deleted_at IS NULL AND u.quarantined_at IS NULL))), '[]'::jsonb),
	'conducta', (SELECT jsonb_build_object('pasos', c.steps, 'nota', c.note) FROM project_conduct c WHERE c.project_id = p.id),
	'anuncio', (SELECT jsonb_build_object('texto', n.body, 'desde', n.starts_at, 'hasta', n.ends_at) FROM project_announcements n WHERE n.project_id = p.id),
	'escala_de_estimacion', (SELECT e.scale FROM project_estimates e WHERE e.project_id = p.id),
	'propiedades', COALESCE((SELECT jsonb_object_agg(o.name, v.value) FROM project_property_values v
		JOIN org_properties o ON o.id = v.property_id WHERE v.project_id = p.id), '{}'::jsonb),
	'referencias_automaticas', COALESCE((SELECT jsonb_agg(jsonb_build_object('prefijo', a.prefix, 'direccion', a.url_template) ORDER BY a.prefix)
		FROM project_autolinks a WHERE a.project_id = p.id), '[]'::jsonb),
	'entornos', COALESCE((SELECT jsonb_agg(jsonb_build_object('nombre', e.name, 'direccion', e.url, 'solo_personas', e.people_only,
		'pide_aprobacion', e.needs_approval, 'solo_verificado', e.verified_only,
		'espera_minutos', e.wait_minutes, 'ventana_dias', e.window_days, 'ventana_desde', e.window_from, 'ventana_hasta', e.window_to, 'ventana_zona', e.window_zone, 'respeta_congelaciones', e.respects_freeze,
		'vistos_buenos', e.approvals_required, 'caduca_horas', e.expire_hours, 'uno_a_la_vez', e.one_at_a_time,
		'solo_lo_del_anterior', e.requires_previous, 'minutos_en_el_anterior', e.previous_minutes, 'vuelta_atras_automatica', e.auto_rollback, 'solo_versiones', e.released_only, 'autores_sin_visto_bueno', e.authors_excluded, 'pide_solo', e.auto_request, 'variables', e.variables, 'insignia_publica', e.public_badge, 'limite_en_curso_minutos', e.run_timeout_minutes,
		'despliegan', COALESCE((SELECT jsonb_agg(u.handle ORDER BY u.handle) FROM environment_deployers d JOIN users u ON u.id = d.user_id WHERE d.environment_id = e.id), '[]'::jsonb),
		'despliegan_equipos', COALESCE((SELECT jsonb_agg(t.slug ORDER BY t.slug) FROM teams t WHERE t.id = ANY(e.deployer_team_ids)), '[]'::jsonb),
		'aprueban', COALESCE((SELECT jsonb_agg(u.handle ORDER BY u.handle) FROM users u WHERE u.id = ANY(e.approver_ids)), '[]'::jsonb),
		'aprueban_equipos', COALESCE((SELECT jsonb_agg(t.slug ORDER BY t.slug) FROM teams t WHERE t.id = ANY(e.approver_team_ids)), '[]'::jsonb)) ORDER BY e.position, e.name)
		FROM environments e WHERE e.project_id = p.id AND e.removed_at IS NULL), '[]'::jsonb),
	'respuestas_guardadas', COALESCE((SELECT jsonb_agg(jsonb_build_object('titulo', s.title, 'texto', s.body) ORDER BY s.title)
		FROM shared_replies s WHERE s.project_id = p.id), '[]'::jsonb),
	'issues_que_se_repiten', COALESCE((SELECT jsonb_agg(jsonb_build_object('titulo', r.title, 'texto', r.body, 'plantilla', r.template,
		'etiquetas', (SELECT COALESCE(jsonb_agg(l.name ORDER BY l.name), '[]'::jsonb) FROM labels l WHERE l.id = ANY(r.label_ids)),
		'asignados', (SELECT COALESCE(jsonb_agg(a.name ORDER BY a.name), '[]'::jsonb) FROM unnest(r.assignees) AS a(name)
			WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.handle = a.name AND (u.deleted_at IS NOT NULL OR u.quarantined_at IS NOT NULL))),
		'tipo', (SELECT t.name FROM issue_types t WHERE t.id = r.type_id),
		'cada', r.every, 'dias_de_la_semana', r.weekdays, 'cada_semanas', r.every_weeks, 'dia_del_mes', r.month_day, 'hora', r.hour, 'no_si_sigue_abierto', r.skip_if_open,
		'abiertas_a_la_vez', r.max_open, 'en_la_cola', r.queue, 'prioridad', r.priority, 'pide_saber', r.needs,
		'carpetas', r.folders, 'talla', r.size, 'nivel', r.level,
		'plan', (SELECT jsonb_agg((t.value - 'label_ids') || jsonb_build_object('etiquetas', (SELECT COALESCE(jsonb_agg(l.name ORDER BY l.name), '[]'::jsonb)
			FROM labels l WHERE t.value->'label_ids' ? l.id::text)) ORDER BY t.ord) FROM jsonb_array_elements(r.plan) WITH ORDINALITY AS t(value, ord)),
		'encendido', r.enabled) ORDER BY r.created_at)
		FROM recurring_issues r WHERE r.project_id = p.id), '[]'::jsonb),
	'automatizaciones', COALESCE((SELECT jsonb_agg(jsonb_build_object('cuando', r.trigger, 'accion', r.action,
		'etiqueta', (SELECT l.name FROM labels l WHERE l.id = r.label_id),
		'pone_la_etiqueta', (SELECT l.name FROM labels l WHERE l.id = r.add_label_id),
		'dias_sin_actividad', r.stale_days,
		'asigna_a', COALESCE((SELECT u.handle FROM users u WHERE u.id = r.assignee_user_id AND u.deleted_at IS NULL AND u.quarantined_at IS NULL),
			NULLIF(r.assignee_agent, '')),
		'tablero', (SELECT b.number FROM boards b WHERE b.id = r.board_id),
		'campo', (SELECT f.name FROM board_fields f WHERE f.id = r.field_id),
		'opcion', (SELECT o.name FROM board_options o WHERE o.id = r.option_id),
		'encendida', r.enabled) ORDER BY r.created_at)
		FROM automation_rules r WHERE r.project_id = p.id), '[]'::jsonb))
	FROM projects p WHERE p.id = $1`

func (w *writing) settings(ctx context.Context) error {
	var doc []byte
	if err := w.s.Pool.QueryRow(rls.WithOrg(ctx, w.p.OrgID), settingsQuery, w.p.ID).Scan(&doc); err != nil {
		return err
	}
	if err := w.b.json(SettingsName, json.RawMessage(doc)); err != nil {
		return err
	}
	return w.deployments(ctx)
}

// DeploymentsName es el historial de despliegues dentro del zip.
const DeploymentsName = "despliegues.json"

const deploymentsCap = 5000

// Los más nuevos primero; el nombre de una cuenta borrada o apartada no sale.
const deploymentsQuery = `SELECT COALESCE(jsonb_agg(x ORDER BY x.pedido DESC), '[]'::jsonb) FROM (
	SELECT e.name AS entorno, d.tx AS cambio, d.state AS estado, d.rollback AS vuelta_atras,
		CASE WHEN r.deleted_at IS NULL AND r.quarantined_at IS NULL THEN d.requested_by ELSE '' END AS pedido_por, d.requested_agent AS de_un_agente,
		CASE WHEN a.deleted_at IS NULL AND a.quarantined_at IS NULL THEN d.decided_by ELSE '' END AS decidido_por,
		d.note AS nota, d.outcome_note AS resultado, d.log_url AS registro, d.created_at AS pedido, d.decided_at AS decidido,
		d.started_at AS empezado, d.finished_at AS terminado
	FROM deployments d JOIN environments e ON e.id = d.environment_id
		LEFT JOIN users r ON r.id = d.requested_by_id LEFT JOIN users a ON a.id = d.decided_by_id
	WHERE d.project_id = $1 ORDER BY d.created_at DESC LIMIT $2) x`

func (w *writing) deployments(ctx context.Context) error {
	var doc []byte
	if err := w.s.Pool.QueryRow(rls.WithOrg(ctx, w.p.OrgID), deploymentsQuery, w.p.ID, deploymentsCap+1).Scan(&doc); err != nil {
		return err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(doc, &rows); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	if len(rows) > deploymentsCap {
		rows = rows[:deploymentsCap]
		w.note("Despliegues: van los %d más recientes.", deploymentsCap)
	}
	return w.b.json(DeploymentsName, rows)
}
