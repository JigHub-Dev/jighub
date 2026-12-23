package accounts

import (
	"context"

	"github.com/google/uuid"
)

// Lo de comunidad que «Descargar tus datos» lleva además de lo de mis_datos.go. Cada consulta filtra por las cuentas de quien
// lo pide; de lo de otras personas solo va el nombre de lo que ella misma sigue o apoya.

// misDatosComunidad son las secciones de listas, novedades vistas, ayudas reconocidas y patrocinio. ids son la persona y sus agentes.
func (s *Service) misDatosComunidad(ctx context.Context, me uuid.UUID, ids []uuid.UUID) []struct {
	key  string
	read func() ([]byte, error)
} {
	query := func(sql string, arg any) func() ([]byte, error) {
		return func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(ctx, sql, arg).Scan(&raw)
			return raw, err
		}
	}
	return []struct {
		key  string
		read func() ([]byte, error)
	}{
		{"proyectos_en_tus_listas", query(`SELECT coalesce(json_agg(json_build_object('lista', l.name, 'proyecto_id', i.project_id,
			'desde', i.created_at) ORDER BY l.name, i.created_at), '[]')
			FROM project_list_items i JOIN project_lists l ON l.id = i.list_id WHERE l.user_id = $1`, me)},
		// Hasta dónde se miró: las novedades de jighub y el parte del enjambre. La clave de un proyecto es su id.
		{"novedades_vistas", query(`SELECT coalesce(json_agg(json_strip_nulls(json_build_object('cuenta', u.handle,
			'que', CASE e.key WHEN '' THEN 'el parte de todos tus proyectos' WHEN 'novedades' THEN 'las novedades de jighub'
				ELSE 'el parte de un proyecto' END,
			'proyecto_id', CASE WHEN e.key NOT IN ('', 'novedades') THEN e.key END,
			'hasta', e.value)) ORDER BY u.handle, e.key), '[]')
			FROM notification_prefs p JOIN users u ON u.id = p.user_id CROSS JOIN LATERAL jsonb_each_text(p.report_seen) AS e
			WHERE p.user_id = ANY($1)`, ids)},
		{"conversaciones_visitadas", query(`SELECT coalesce(json_agg(json_build_object('proyecto_id', v.project_id, 'en', v.subject_kind,
			'numero', v.subject_key, 'visto', v.seen_at) ORDER BY v.seen_at), '[]')
			FROM conversation_visits v WHERE v.user_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = v.project_id AND q.quarantined_at IS NOT NULL)`, ids)},
		// La ayuda sin commits que quien mantiene os anotó y la que tú anotaste a otras cuentas (de esas, solo cuándo y qué).
		{"ayudas_reconocidas", query(`SELECT coalesce(json_agg(json_strip_nulls(json_build_object('cuenta', u.handle, 'proyecto_id', h.project_id,
			'ayuda', h.kind, 'desde', h.created_at, 'quitada', h.declined_at)) ORDER BY h.created_at, u.handle, h.kind), '[]')
			FROM help_credits h JOIN users u ON u.id = h.user_id WHERE h.user_id = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = h.project_id AND q.quarantined_at IS NOT NULL)`, ids)},
		{"ayudas_que_anotaste", query(`SELECT coalesce(json_agg(json_build_object('proyecto_id', h.project_id, 'ayuda', h.kind, 'desde', h.created_at)
			ORDER BY h.created_at, h.kind), '[]') FROM help_credits h WHERE h.recorded_by = ANY($1)
			AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = h.project_id AND q.quarantined_at IS NOT NULL)`, ids)},
		{"tu_pagina_de_patrocinio", query(`SELECT coalesce(json_agg(json_build_object('titular', s.headline, 'presentacion', s.body,
			'moneda', s.currency, 'activa', s.active, 'creada', s.created_at,
			'niveles', (SELECT coalesce(json_agg(json_build_object('nombre', t.name, 'descripcion', t.description,
				'importe_en_unidades_menores', t.amount_minor) ORDER BY t.position), '[]') FROM sponsor_tiers t WHERE t.profile_id = s.id))), '[]')
			FROM sponsor_profiles s WHERE s.user_id = $1`, me)},
		{"patrocinios_que_hiciste", query(`SELECT coalesce(json_agg(json_build_object('a', coalesce(u.handle, o.slug), 'nivel', x.tier_name,
			'importe_en_unidades_menores', x.amount_minor, 'moneda', x.currency, 'cada', x.period, 'privacidad', x.privacy,
			'mensaje', x.message, 'estado', x.state, 'cuando', x.created_at) ORDER BY x.created_at), '[]')
			FROM sponsorships x JOIN sponsor_profiles s ON s.id = x.profile_id
			LEFT JOIN users u ON u.id = s.user_id LEFT JOIN organizations o ON o.id = s.org_id
			WHERE x.sponsor_id = $1`, me)},
	}
}
