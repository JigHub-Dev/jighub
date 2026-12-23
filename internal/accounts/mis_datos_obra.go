package accounts

import (
	"context"

	"github.com/google/uuid"
)

// La obra propia que no es una conversación: las versiones que escribió, los archivos que subió a ellas, lo que dispuso para
// sus agentes, los avisos de análisis que descartó con su motivo, sus reportes de seguridad, sus búsquedas guardadas y sus
// colecciones. Cada consulta filtra por las cuentas de quien lo pide.

// misDatosObra son esas secciones. ids son la persona y sus agentes.
func (s *Service) misDatosObra(ctx context.Context, ids []uuid.UUID) []struct {
	key  string
	read func() ([]byte, error)
} {
	query := func(sql string) func() ([]byte, error) {
		return func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(ctx, sql, ids).Scan(&raw)
			return raw, err
		}
	}
	return []struct {
		key  string
		read func() ([]byte, error)
	}{
		// Los de principal que jighub le atribuye. La vista se recorre solo en los proyectos donde puede haber algo suyo. El motivo
		// va como «titulo»: de un proyecto que ya no lee se queda en el número y la fecha.
		{"cambios_tuyos_que_entraron", query(`SELECT coalesce(json_agg(x.fila ORDER BY x.cuando, x.cambio), '[]') FROM (
			SELECT json_build_object('proyecto_id', t.project_id, 'cambio', t.tx, 'titulo', t.motive, 'cuando', t.landed_at) AS fila,
				t.landed_at AS cuando, t.tx AS cambio
			FROM change_authors a JOIN trunk_index t ON t.project_id = a.project_id AND t.tx = a.tx
			WHERE a.author_id = ANY($1) AND a.project_id IN (
				SELECT project_id FROM change_authorship WHERE author_id = ANY($1)
				UNION SELECT p.id FROM projects p JOIN jig_name_links l ON l.org_id = p.org_id WHERE l.user_id = ANY($1)
				UNION SELECT project_id FROM proposals WHERE author_id = ANY($1)
				UNION SELECT ia.project_id FROM imported_authors ia JOIN identities i ON lower(i.email) = ia.email AND i.email_verified
					WHERE i.user_id = ANY($1))
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = a.project_id AND q.quarantined_at IS NOT NULL)
			ORDER BY t.landed_at DESC, t.tx DESC LIMIT 20000) x`)},
		// El texto, solo de las publicadas: un borrador lo pueden haber reescrito quienes mantienen el proyecto y solo lo ve
		// quien puede publicar. Sin solo_tuyo: de un proyecto que ya no lee, ni el título ni el texto.
		{"versiones_que_creaste", query(`SELECT coalesce(json_agg(json_strip_nulls(json_build_object('proyecto_id', r.project_id,
			'etiqueta', r.tag, 'borrador', CASE WHEN r.state = 'draft' THEN true END,
			'titulo', CASE WHEN r.state = 'published' THEN r.title END, 'texto', CASE WHEN r.state = 'published' THEN r.notes_md END,
			'cambio', r.tx, 'creada', r.created_at, 'publicada', r.published_at)) ORDER BY r.created_at), '[]')
			FROM releases r WHERE r.created_by_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = r.project_id AND q.quarantined_at IS NOT NULL)`)},
		{"partes_diarios_al_chat_que_encendiste", query(`SELECT coalesce(json_agg(json_build_object('proyecto_id', w.project_id,
			'formato', w.format, 'hora', w.daily_hour, 'zona', w.daily_zone) ORDER BY w.created_at), '[]')
			FROM webhooks w WHERE w.daily_by = ANY($1)`)},
		{"archivos_que_subiste_a_versiones", query(`SELECT coalesce(json_agg(json_build_object('proyecto_id', r.project_id,
			'version', r.tag, 'nombre', a.name, 'bytes', a.size, 'sha256', a.sha256, 'subido', a.uploaded_at) ORDER BY a.uploaded_at), '[]')
			FROM release_attachments a JOIN releases r ON r.id = a.release_id WHERE a.uploaded_by_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = r.project_id AND q.quarantined_at IS NOT NULL)`)},
		{"ajustes_de_tus_agentes", query(`SELECT coalesce(json_agg(json_strip_nulls(json_build_object('agente', u.handle,
			'cambios_por_hora', l.per_hour, 'archivos_por_cambio', l.max_files,
			'horario', CASE WHEN h.agent_id IS NOT NULL THEN json_build_object('zona', h.timezone, 'dias', h.days,
				'desde_minuto', h.from_min, 'hasta_minuto', h.to_min) END,
			'cola_solo_etiquetas', q.labels, 'cola_solo_carpetas', q.folders, 'troncos', t.trunks)) ORDER BY u.handle), '[]')
			FROM users u LEFT JOIN agent_limits l ON l.agent_id = u.id LEFT JOIN agent_hours h ON h.agent_id = u.id
			LEFT JOIN agent_queue_rules q ON q.agent_id = u.id LEFT JOIN agent_trunks t ON t.agent_id = u.id
			WHERE u.id = ANY($1) AND u.kind = 'agent'
			AND (l.agent_id IS NOT NULL OR h.agent_id IS NOT NULL OR q.agent_id IS NOT NULL OR t.agent_id IS NOT NULL)`)},
		{"avisos_de_analisis_que_descartaste", query(`SELECT coalesce(json_agg(json_build_object('proyecto_id', d.project_id,
			'herramienta', d.tool, 'texto', d.reason, 'cuando', d.dismissed_at, 'solo_tuyo', true) ORDER BY d.dismissed_at), '[]')
			FROM analysis_dismissal d WHERE d.dismissed_by = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = d.project_id AND q.quarantined_at IS NOT NULL)`)},
		// El título y el texto del reporte y cada mensaje no se editan: son de quien los escribió. La respuesta, el estado y el
		// aviso publicado los escribe quien mantiene y no van.
		{"reportes_de_seguridad_que_enviaste", query(`SELECT coalesce(json_agg(json_strip_nulls(json_build_object('proyecto_id', r.project_id,
			'titulo', r.title, 'texto', r.body, 'afecta', NULLIF(r.affected, ''), 'cuando', r.created_at, 'solo_tuyo', true))
			ORDER BY r.created_at), '[]') FROM security_reports r WHERE r.reporter_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = r.project_id AND q.quarantined_at IS NOT NULL)`)},
		{"mensajes_en_reportes_de_seguridad", query(`SELECT coalesce(json_agg(json_build_object('proyecto_id', m.project_id,
			'texto', m.body, 'cuando', m.created_at, 'solo_tuyo', true) ORDER BY m.created_at, m.id), '[]')
			FROM security_report_messages m WHERE m.author_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = m.project_id AND q.quarantined_at IS NOT NULL)`)},
		{"busquedas_de_codigo_guardadas", query(`SELECT coalesce(json_agg(json_build_object('busqueda', s.query, 'expresion_regular', s.regex,
			'mayusculas', s.match_case, 'palabra_entera', s.whole_word, 'meta', s.goal, 'creada', s.created_at) ORDER BY s.created_at), '[]')
			FROM code_searches s WHERE s.user_id = ANY($1)`)},
		// Solo las personales (las de una organización son de ella) y, de su contenido, solo los proyectos públicos.
		{"colecciones_que_creaste", query(`SELECT coalesce(json_agg(json_build_object('direccion', c.slug, 'titulo', c.title,
			'descripcion', c.description, 'creada', c.created_at,
			'proyectos_publicos', (SELECT coalesce(json_agg(o.slug || '/' || p.slug ORDER BY i.position), '[]')
				FROM collection_items i JOIN projects p ON p.id = i.project_id JOIN organizations o ON o.id = p.org_id
				WHERE i.collection_id = c.id AND p.visibility = 'public' AND p.quarantined_at IS NULL)) ORDER BY c.created_at), '[]')
			FROM collections c WHERE c.created_by = ANY($1) AND c.org_id IS NULL`)},
	}
}
