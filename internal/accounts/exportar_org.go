package accounts

// «Descargar los datos de la organización» (docs/diseno/exportar-organizacion.md): lo que es de la organización y no de un
// proyecto, en un solo JSON. El código, los issues y la wiki de cada proyecto van en la exportación del proyecto. Sin
// correos, secretos, tokens ni llaves.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// OrgData es el archivo: cada clave es una sección.
type OrgData map[string]any

// orgExportCap es lo más que trae cada sección; lo que se recorta se nombra en `recortado`.
const orgExportCap = 20000

// OrgExportSections son las secciones del archivo, en el orden en que se leen.
var OrgExportSections = func() []string {
	out := []string{}
	for _, s := range orgSections {
		out = append(out, s.key)
	}
	return out
}()

// sqlHandle nombra una cuenta sin decir nada de la que se borró o está apartada.
func sqlHandle(alias string) string {
	return "CASE WHEN " + alias + ".deleted_at IS NULL AND " + alias + ".quarantined_at IS NULL THEN " + alias + ".handle ELSE '(cuenta no disponible)' END"
}

// sqlLiveProject deja fuera el proyecto apartado por una restauración.
func sqlLiveProject(alias string) string {
	return alias + ".quarantined_at IS NULL AND " + alias + ".restore_closed_at IS NULL"
}

// orgSections: cada consulta recibe la organización en $1 y da filas que salen tal cual.
var orgSections = []struct{ key, sql string }{
	{"organizacion", `SELECT slug AS nombre_corto, name AS nombre, description AS descripcion, website AS web, private AS privada,
		profile_readme AS presentacion, require_strong_auth AS exige_dos_pasos, require_sso AS exige_sso,
		session_max_hours AS horas_maximas_de_sesion, mail_verified_domains_only AS correo_solo_a_sus_dominios,
		forbid_push_mirror AS prohibe_espejo_saliente, created_at AS creada,
		EXISTS (SELECT 1 FROM org_deletion_grace g WHERE g.org_id = organizations.id) AS borrado_solo_con_margen
		FROM organizations WHERE id = $1`},
	{"miembros", `SELECT ` + sqlHandle("u") + ` AS usuario, CASE WHEN u.deleted_at IS NULL AND u.quarantined_at IS NULL THEN u.display_name ELSE '' END AS nombre,
		m.role AS papel, m.created_at AS desde
		FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = $1 AND NOT m.unaccepted ORDER BY u.handle`},
	{"agentes_de_la_organizacion", `SELECT u.handle AS usuario, u.display_name AS nombre, u.declared_model AS modelo, u.disabled_at IS NOT NULL AS desactivado
		FROM users u WHERE u.responsible_org_id = $1 AND u.kind = 'agent' AND u.deleted_at IS NULL AND u.quarantined_at IS NULL ORDER BY u.handle`},
	{"equipos", `SELECT t.slug AS nombre_corto, t.name AS nombre, t.description AS descripcion, up.slug AS dentro_de,
		(SELECT coalesce(json_agg(json_build_object('usuario', u.handle, 'lo_gestiona', tm.maintainer) ORDER BY u.handle), '[]'::json)
			FROM team_members tm JOIN users u ON u.id = tm.user_id
			WHERE tm.team_id = t.id AND u.deleted_at IS NULL AND u.quarantined_at IS NULL) AS miembros,
		CASE WHEN t.review_method <> '' THEN json_build_object('forma', t.review_method, 'a_cuantas', t.review_count) END AS reparto_de_revisiones
		FROM teams t LEFT JOIN teams up ON up.id = t.parent_team_id WHERE t.org_id = $1 ORDER BY t.slug`},
	{"proyectos", `SELECT p.slug AS nombre_corto, p.name AS nombre, p.description AS descripcion, p.visibility AS visibilidad, p.topics AS temas,
		p.homepage AS web, p.created_at AS creado, p.archived_at AS archivado, p.issues_off AS issues_apagados, p.wiki_off AS wiki_apagada,
		NOT p.discussions_on AS discusiones_apagadas, p.wiki_read_only AS wiki_solo_lectura,
		p.discussions_read_only AS discusiones_solo_lectura,
		EXISTS (SELECT 1 FROM project_templates pt WHERE pt.project_id = p.id) AS es_plantilla,
		(SELECT pd.delete_at FROM project_deletions pd WHERE pd.project_id = p.id) AS se_borra,
		(SELECT coalesce(json_object_agg(d.name, v.value), '{}'::json) FROM project_property_values v
			JOIN org_properties d ON d.id = v.property_id WHERE v.project_id = p.id) AS propiedades
		FROM projects p WHERE p.org_id = $1 AND ` + sqlLiveProject("p") + ` ORDER BY p.slug`},
	{"accesos_a_proyectos", `SELECT p.slug AS proyecto, u.handle AS usuario, t.slug AS equipo, r.role AS papel, cr.name AS papel_propio,
		r.created_at AS desde, r.expires_at AS caduca
		FROM project_roles r JOIN projects p ON p.id = r.project_id
		LEFT JOIN users u ON u.id = r.user_id AND u.deleted_at IS NULL AND u.quarantined_at IS NULL
		LEFT JOIN teams t ON t.id = r.team_id
		LEFT JOIN org_custom_roles cr ON cr.id = r.custom_role_id
		WHERE r.org_id = $1 AND ` + sqlLiveProject("p") + ` AND (u.id IS NOT NULL OR t.id IS NOT NULL)
			AND (r.expires_at IS NULL OR r.expires_at > now() OR r.fallback_role IS NOT NULL)
		ORDER BY p.slug, u.handle, t.slug`},
	{"cargos", `SELECT ` + sqlHandle("u") + ` AS usuario, d.duty AS cargo, d.created_at AS desde
		FROM org_duties d JOIN users u ON u.id = d.user_id WHERE d.org_id = $1 ORDER BY d.duty, u.handle`},
	{"tope_de_los_agentes", `SELECT max_role AS papel_maximo, updated_at AS desde FROM org_agent_ceiling WHERE org_id = $1`},
	{"aprobacion_de_tokens", `SELECT since AS exigida_desde FROM org_token_approval_policy WHERE org_id = $1`},
	{"roles_propios", `SELECT name AS nombre, base_role AS papel_base, permissions AS permisos FROM org_custom_roles WHERE org_id = $1 ORDER BY name`},
	{"reglas", `SELECT max_visibility AS visibilidad_maxima, require_review AS exige_revision, max_token_days AS dias_maximos_de_token,
		min_approvals AS vistos_buenos_minimos, dismiss_on_push AS caduca_el_visto_bueno,
		require_resolved AS exige_conversaciones_resueltas FROM org_rules WHERE org_id = $1`},
	{"privilegios_de_miembros", `SELECT owners_create_projects AS solo_duenos_crean_proyectos, owners_create_teams AS solo_duenos_crean_equipos,
		max_visibility AS visibilidad_maxima_de_los_miembros, base_role AS permiso_base,
		owners_invite_outside AS solo_duenos_invitan_fuera FROM org_member_privileges WHERE org_id = $1`},
	{"proyectos_nuevos", `SELECT visibility AS visibilidad, labels AS etiquetas, issues_off AS issues_apagados, wiki_off AS wiki_apagada,
		discussions_off AS discusiones_apagadas FROM org_new_project_settings WHERE org_id = $1`},
	{"propiedades", `SELECT name AS nombre, kind AS clase, options AS valores, required AS obligatoria, default_value AS por_omision
		FROM org_properties WHERE org_id = $1 ORDER BY name`},
	{"tipos_de_issue", `SELECT name AS nombre, color FROM issue_types WHERE org_id = $1 ORDER BY name`},
	{"etiquetas", `SELECT name AS nombre, color, description AS descripcion FROM labels WHERE org_id = $1 AND project_id IS NULL ORDER BY name`},
	{"referencias_automaticas", `SELECT prefix AS prefijo, url_template AS direccion FROM org_autolinks WHERE org_id = $1 ORDER BY prefix`},
	// De la conexión SSO salen solo las reglas de grupos: ni secretos, ni certificados, ni direcciones del proveedor.
	{"reglas_de_grupos_sso", `SELECT r.group_value AS grupo, r.role AS papel, t.slug AS equipo, r.created_at AS desde
		FROM sso_group_rules r LEFT JOIN teams t ON t.id = r.team_id AND t.org_id = r.org_id
		WHERE r.org_id = $1 ORDER BY r.group_value, t.slug`},
	{"dominios", `SELECT domain AS dominio, verified_at AS comprobado FROM org_domains WHERE org_id = $1 ORDER BY domain`},
	{"redes_permitidas", `SELECT cidrs AS redes FROM org_networks WHERE org_id = $1`},
	// Del destino, solo el servidor: la dirección entera puede llevar la credencial.
	{"webhooks", `SELECT w.name AS nombre, p.slug AS proyecto, w.url_host AS servidor_de_destino, w.format AS formato, w.events AS eventos, w.active AS activo
		FROM webhooks w LEFT JOIN projects p ON p.id = w.project_id
		WHERE w.org_id = $1 AND (p.id IS NULL OR ` + sqlLiveProject("p") + `) ORDER BY w.name`},
	{"colecciones", `SELECT c.slug AS nombre_corto, c.title AS titulo, c.description AS descripcion,
		(SELECT coalesce(json_agg(p.slug ORDER BY i.position), '[]'::json) FROM collection_items i JOIN projects p ON p.id = i.project_id
			WHERE i.collection_id = c.id AND p.org_id = c.org_id AND ` + sqlLiveProject("p") + `) AS proyectos
		FROM collections c WHERE c.org_id = $1 ORDER BY c.slug`},
	{"discusiones_de_la_organizacion", `SELECT p.slug AS en_el_proyecto FROM org_discussions d JOIN projects p ON p.id = d.project_id
		WHERE d.org_id = $1 AND ` + sqlLiveProject("p")},
	{"anuncio", `SELECT body AS texto, starts_at AS desde, ends_at AS hasta FROM org_announcements WHERE org_id = $1`},
	{"enlaces", `SELECT label AS rotulo, url AS direccion FROM org_links WHERE org_id = $1 ORDER BY position`},
	{"contacto", `SELECT location AS lugar, contact_email AS correo FROM org_contacts WHERE org_id = $1`},
	// Lo demás de su página: la foto, el diseño propio con sus imágenes, lo fijado y la página de patrocinio (sin quién apoya).
	{"imagen", `SELECT content_type AS tipo, translate(encode(large, 'base64'), E'\n', '') AS base64, updated_at AS cambiada
		FROM org_images WHERE org_id = $1`},
	{"diseno_de_la_pagina", `SELECT draft AS borrador, published AS publicado, previous AS anterior, updated_at AS cambiado
		FROM org_designs WHERE org_id = $1`},
	{"imagenes_del_diseno", `SELECT src AS origen, content_type AS tipo, public AS publica, translate(encode(data, 'base64'), E'\n', '') AS base64
		FROM org_design_images WHERE org_id = $1 ORDER BY src`},
	{"proyectos_fijados_en_la_pagina", `SELECT p.slug AS proyecto, f.position AS posicion FROM profile_pins f JOIN projects p ON p.id = f.project_id
		WHERE f.owner_org_id = $1 AND p.org_id = f.owner_org_id AND ` + sqlLiveProject("p") + ` ORDER BY f.position`},
	{"pagina_de_patrocinio", `SELECT s.headline AS titular, s.body AS presentacion, s.currency AS moneda, s.active AS activa,
		(SELECT coalesce(json_agg(json_build_object('nombre', t.name, 'descripcion', t.description, 'importe_en_unidades_menores', t.amount_minor)
			ORDER BY t.position), '[]'::json) FROM sponsor_tiers t WHERE t.profile_id = s.id) AS niveles
		FROM sponsor_profiles s WHERE s.org_id = $1`},
	// Las de un proyecto van en su exportación.
	{"respuestas_compartidas", `SELECT title AS titulo, body AS texto FROM shared_replies
		WHERE org_id = $1 AND project_id IS NULL ORDER BY title`},
	{"categorias_de_discusion", `SELECT c.slug AS nombre_corto, c.name AS nombre, c.description AS descripcion, c.kind AS clase, c.archived AS archivada
		FROM org_discussions d JOIN projects p ON p.id = d.project_id JOIN discussion_categories c ON c.project_id = p.id
		WHERE d.org_id = $1 AND p.org_id = d.org_id AND ` + sqlLiveProject("p") + ` ORDER BY c.position, c.slug`},
	{"presentacion_para_miembros", `SELECT readme AS texto FROM org_member_readmes WHERE org_id = $1`},
	{"limites_de_interaccion", `SELECT kind AS clase, new_days AS dias_de_recien_llegado, reason AS motivo, created_at AS desde,
		expires_at AS hasta, lifted_at AS levantado FROM org_interaction_limits WHERE org_id = $1 ORDER BY created_at`},
	// Lo oculto o retirado que es de la organización, sin quién lo escribió, lo ocultó o lo apeló.
	{"retiradas_y_apelaciones", `SELECT t.kind AS clase, p.slug AS proyecto, t.reason AS motivo, t.created_at AS desde, t.restored_at AS restaurado,
		t.appeal AS apelacion, t.appealed_at AS apelado, t.outcome AS resultado, t.outcome_note AS respuesta
		FROM takedowns t LEFT JOIN projects p ON p.id = t.project_id AND p.org_id = t.organization_id
		WHERE t.organization_id = $1 AND (p.id IS NULL OR ` + sqlLiveProject("p") + `) ORDER BY t.created_at`},
	{"primera_contribucion_retenida", `SELECT enabled_at AS desde FROM org_first_contribution_holds WHERE org_id = $1`},
	{"topes_de_abiertos", `SELECT open_issues_max AS issues, open_proposals_max AS propuestas, open_discussions_max AS discusiones,
		updated_at AS desde FROM org_open_caps WHERE org_id = $1`},
	{"bloqueados", `SELECT ` + sqlHandle("u") + ` AS usuario, b.reason AS motivo, b.created_at AS desde
		FROM org_blocks b JOIN users u ON u.id = b.user_id WHERE b.org_id = $1 ORDER BY b.created_at`},
	{"tableros", `SELECT b.number AS numero, b.title AS titulo, b.description AS descripcion, b.visibility AS visibilidad, b.created_at AS creado,
		b.closed_at AS cerrado,
		(SELECT coalesce(json_agg(json_build_object('nombre', f.name, 'clase', f.kind,
				'opciones', (SELECT coalesce(json_agg(json_build_object('nombre', o.name, 'color', o.color, 'descripcion', o.description, 'limite', o.item_limit) ORDER BY o.position), '[]'::json)
					FROM board_options o WHERE o.field_id = f.id),
				'iteraciones', (SELECT coalesce(json_agg(json_build_object('titulo', it.title, 'empieza', it.start_on, 'dias', it.days) ORDER BY it.position), '[]'::json)
					FROM board_iterations it WHERE it.field_id = f.id)) ORDER BY f.position), '[]'::json)
			FROM board_fields f WHERE f.board_id = b.id) AS campos,
		(SELECT coalesce(json_agg(json_build_object('nombre', v.name, 'forma', v.layout, 'ajustes', v.config) ORDER BY v.position), '[]'::json)
			FROM board_views v WHERE v.board_id = b.id) AS vistas,
		(SELECT coalesce(json_agg(json_build_object('cuando', r.trigger, 'campo', f.name, 'valor', o.name)), '[]'::json)
			FROM board_rules r JOIN board_fields f ON f.id = r.field_id JOIN board_options o ON o.id = r.option_id WHERE r.board_id = b.id) AS reglas
		FROM boards b WHERE b.org_id = $1 ORDER BY b.number`},
	// De un issue va solo su referencia: su texto está en la exportación del proyecto. Los borradores del tablero, enteros.
	{"tarjetas_de_tableros", `SELECT b.number AS tablero, p.slug AS proyecto, i.issue_number AS issue,
		CASE WHEN i.project_id IS NULL THEN i.title ELSE '' END AS titulo, CASE WHEN i.project_id IS NULL THEN i.body ELSE '' END AS texto,
		i.added_by AS puesta_por, i.added_at AS puesta, i.archived_at AS archivada,
		(SELECT coalesce(json_object_agg(f.name, coalesce(o.name, it.title, v.text_value, v.number_value::text, v.date_value::text)), '{}'::json)
			FROM board_values v JOIN board_fields f ON f.id = v.field_id
			LEFT JOIN board_options o ON o.id = v.option_id LEFT JOIN board_iterations it ON it.id = v.iteration_id
			WHERE v.item_id = i.id) AS valores
		FROM board_items i JOIN boards b ON b.id = i.board_id LEFT JOIN projects p ON p.id = i.project_id
		WHERE b.org_id = $1 AND (i.project_id IS NULL OR (p.org_id = b.org_id AND ` + sqlLiveProject("p") + `))
		ORDER BY b.number, i.position`},
	{"informes_de_tableros", `SELECT b.number AS tablero, s.status AS estado, s.body AS texto, s.starts_on AS empieza, s.target_on AS prevista,
		u.handle AS publicado_por, s.created_at AS publicado
		FROM board_status_updates s JOIN boards b ON b.id = s.board_id JOIN users u ON u.id = s.author_id
		WHERE b.org_id = $1 ORDER BY b.number, s.created_at`},
}

// ExportOrg junta los datos de la organización. Es de sus dueños (authz.OrgExport). base es la dirección de la instalación.
// only deja solo esas secciones; vacío son todas.
func (s *Service) ExportOrg(ctx context.Context, c Caller, org store.Organization, base string, only ...string) (OrgData, error) {
	if err := s.must(ctx, c, authz.OrgExport, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	for _, k := range only {
		if !slices.Contains(OrgExportSections, k) {
			return nil, atField(invalid("No hay una sección «%s». Las que hay: %s.", k, strings.Join(OrgExportSections, ", ")),
				campoerr.Dato{Field: "section", Allowed: OrgExportSections})
		}
	}
	in := rls.WithOrg(ctx, org.ID)
	out := OrgData{}
	cut := []string{}
	for _, sec := range orgSections {
		if len(only) > 0 && !slices.Contains(only, sec.key) {
			continue
		}
		var raw []byte
		sql := fmt.Sprintf("SELECT coalesce(json_agg(x), '[]'::json) FROM (SELECT * FROM (%s) y LIMIT %d) x", sec.sql, orgExportCap+1)
		if err := s.pool.QueryRow(in, sql, org.ID).Scan(&raw); err != nil {
			return nil, fmt.Errorf("sección %s: %w", sec.key, err)
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("sección %s: %w", sec.key, err)
		}
		if len(rows) > orgExportCap {
			rows, cut = rows[:orgExportCap], append(cut, sec.key)
		}
		out[sec.key] = rows
	}
	root := strings.TrimRight(base, "/") + "/" + org.Slug
	out["direccion"] = root
	out["recortado"] = cut
	out["que_no_va"] = "Correos, contraseñas, tokens, llaves, secretos, las direcciones completas de los webhooks, la facturación y la auditoría " +
		"(se descarga aparte). El código, los issues, las propuestas, la wiki, las discusiones y las versiones van en la exportación de cada " +
		"proyecto: " + root + "/<proyecto>/ajustes/exportar o `jh proyecto exportar " + org.Slug + "/<proyecto>`."
	err := s.txIn(ctx, &org.ID, func(ctx context.Context, q *store.Queries) error {
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.OrgExported, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"secciones": len(out) - 3}}.By(c.Actor))
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
