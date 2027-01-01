package accounts

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/pathwatch"
	"jighub/internal/relwatch"
	"jighub/internal/rls"
	"jighub/internal/searchwatch"
	"jighub/internal/secreports"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// «Descargar tus datos» (docs/CUENTAS-Y-PERMISOS.md, «Tus datos y borrar la cuenta»): lo que jighub guarda de una persona y de
// sus agentes, sin secretos ni resúmenes de secretos y sin lo que otros escribieron.

// MyProject es un proyecto propio tal como sale en el archivo.
type MyProject struct {
	Name        string `json:"proyecto"`
	Title       string `json:"nombre"`
	Description string `json:"descripcion,omitempty"`
	Visibility  string `json:"visibilidad"`
	Page        string `json:"pagina"`
	Code        string `json:"codigo_zip"`
	Export      string `json:"exportacion_completa"`
}

// MyData es el archivo: cada clave es una sección.
type MyData map[string]any

// Export junta los datos de quien lo pide. base es la dirección de la instalación, para los enlaces de sus proyectos.
func (s *Service) Export(ctx context.Context, c Caller, base string) (MyData, error) {
	if !c.Actor.IsHuman() {
		return nil, s.denied(ctx, c, nil, "account.export", "user", c.Actor.Handle)
	}
	all := rls.Maintenance(ctx, "lo que una persona escribió está repartido entre organizaciones; cada consulta filtra por su cuenta") // idioma: no
	me := c.Actor.ID
	agents, err := s.q.ListAgentsOfUser(all, &me)
	if err != nil {
		return nil, err
	}
	ids := []uuid.UUID{me}
	for _, a := range agents {
		ids = append(ids, a.ID)
	}

	mine := func(f func(context.Context, uuid.UUID) ([]byte, error)) func() ([]byte, error) {
		return func() ([]byte, error) { return f(all, me) }
	}
	ours := func(f func(context.Context, []uuid.UUID) ([]byte, error)) func() ([]byte, error) {
		return func() ([]byte, error) { return f(all, ids) }
	}
	sections := []struct {
		key  string
		read func() ([]byte, error)
	}{
		{"cuenta", mine(s.q.MisDatosCuenta)},
		{"correos", mine(s.q.MisDatosCorreos)},
		{"entradas_con_otros_servicios", mine(s.q.MisDatosEntradas)},
		{"passkeys", mine(s.q.MisDatosPasskeys)},
		{"verificacion_en_dos_pasos", mine(s.q.MisDatosDosPasos)},
		{"sesiones", mine(s.q.MisDatosSesiones)},
		{"dispositivos_conocidos", mine(s.q.MisDatosDispositivos)},
		{"versiones_de_cliente", ours(s.q.MisDatosClientes)},
		{"aceptaciones_legales", mine(s.q.MisDatosAceptaciones)},
		{"organizaciones", mine(s.q.MisDatosOrganizaciones)},
		{"accesos_a_proyectos", mine(s.q.MisDatosAccesos)},
		{"borrados_de_proyectos_que_programaste", mine(s.q.MisDatosBorradosProgramados)},
		{"agentes", mine(s.q.MisDatosAgentes)},
		{"traspasos_de_agentes", mine(s.q.MisDatosTraspasosDeAgentes)},
		{"tokens", ours(s.q.MisDatosTokens)},
		{"runners", mine(s.q.MisDatosRunners)},
		{"aplicaciones_que_registraste", mine(s.q.MisDatosAplicaciones)},
		{"aplicaciones_autorizadas", ours(s.q.MisDatosAutorizaciones)},
		{"preferencias_de_avisos", mine(s.q.MisDatosAvisos)},
		{"telefonos_con_avisos", mine(s.q.MisDatosTelefonos)},
		{"avisos_de_version_y_marcadores", func() ([]byte, error) { return relwatch.Export(all, s.pool, me) }},
		{"busquedas_guardadas", func() ([]byte, error) { return searchwatch.Export(all, s.pool, me) }},
		{"rutas_que_sigues", func() ([]byte, error) { return pathwatch.Export(all, s.pool, me) }},
		{"funciones_y_lineas_que_sigues", func() ([]byte, error) { return pathwatch.ExportCode(all, s.pool, me) }},
		{"ofrecimientos_de_ayuda", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'area', area,
				'tarea', issue_number, 'texto', body, 'estado', status, 'respuesta', reply, 'desde', created_at) ORDER BY created_at), '[]')
				FROM help_offers x WHERE (x.user_id = ANY($1) OR x.root_id = ANY($1))
				AND NOT EXISTS (SELECT 1 FROM projects q WHERE q.id = x.project_id AND q.quarantined_at IS NOT NULL)`, ids).Scan(&raw)
			return raw, err
		}},
		{"avisos_de_analisis", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'desde', created_at)
				ORDER BY created_at), '[]') FROM analysis_follow WHERE user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"categorias_de_discusiones_que_sigues", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'categoria_id', category_id,
				'etiqueta_id', label_id, 'desde', created_at) ORDER BY created_at), '[]') FROM discussion_follows WHERE user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"guardado_para_despues", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', f.project_id,
				'discusion', d.number, 'pagina_de_la_wiki', p.slug, 'desde', f.created_at) ORDER BY f.created_at), '[]')
				FROM saved_later f LEFT JOIN discussions d ON d.id = f.discussion_id LEFT JOIN wiki_pages p ON p.id = f.page_id
				WHERE f.user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"pospuesto_en_lo_que_espera_por_ti", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('que', thing, 'hasta', until, 'desde', created_at)
				ORDER BY created_at), '[]') FROM waiting_snoozes WHERE user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"reportes_de_seguridad", func() ([]byte, error) { return secreports.Export(all, s.pool, me) }},
		{"proyectos_que_observas", mine(s.q.MisDatosSuscripciones)},
		{"issues_y_discusiones_que_sigues_o_silenciaste", ours(s.q.MisDatosConversacionesSeguidas)},
		{"estrellas", mine(s.q.MisDatosEstrellas)},
		{"sigues_a", mine(s.q.MisDatosSigues)},
		{"cuentas_bloqueadas", mine(s.q.MisDatosBloqueos)},
		{"listas", mine(s.q.MisDatosListas)},
		{"enlaces_del_perfil", mine(s.q.MisDatosPerfil)},
		{"proyectos_fijados_en_tu_perfil", mine(s.q.MisDatosFijados)},
		{"estado_del_perfil", mine(s.q.MisDatosEstado)},
		{"diseno_del_perfil", mine(s.q.MisDatosDiseno)},
		{"imagenes_del_diseno", mine(s.q.MisDatosDisenoImagenes)},
		{"diseno_de_tus_organizaciones", mine(s.q.MisDatosDisenoOrganizaciones)},
		{"imagenes_del_diseno_de_tus_organizaciones", mine(s.q.MisDatosDisenoImagenesOrganizaciones)},
		{"respuestas_guardadas", mine(s.q.MisDatosRespuestas)},
		{"filtros_guardados", mine(s.q.MisDatosFiltros)},
		{"busquedas_de_issues_guardadas", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('nombre', name, 'busqueda', search, 'de', kind, 'creada', created_at)
				ORDER BY created_at), '[]') FROM user_issue_views WHERE user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"tareas_apartadas", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', c.project_id, 'issue', i.number,
				'desde', c.claimed_at, 'quitada', c.removed_at) ORDER BY c.claimed_at), '[]')
				FROM issue_claims c JOIN issues i ON i.id = c.issue_id WHERE c.user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"cambios_dados_por_vistos", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'cambio', tx, 'visto', seen_at)
				ORDER BY seen_at, project_id, tx), '[]') FROM change_seen WHERE user_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		// El motivo y el nombre de la tarea pueden venir de lo que escribió otra persona: sin acceso al proyecto no salen.
		{"pedidos_que_mandaste_deshacer", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_strip_nulls(json_build_object('proyecto_id', project_id,
				'issue', CASE WHEN source_kind = 'issue' THEN source END, 'titulo', CASE WHEN source_kind = 'task' THEN source END,
				'texto', motive, 'estado', state, 'pedido', created_at)) ORDER BY created_at), '[]')
				FROM request_undos WHERE created_by = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"comentarios_y_descripciones", ours(s.q.MisDatosComentarios)},
		{"issues", ours(s.q.MisDatosIssues)},
		{"propuestas", ours(s.q.MisDatosPropuestas)},
		{"discusiones", ours(s.q.MisDatosDiscusiones)},
		{"preguntas_de_agentes", ours(s.q.MisDatosPreguntasDeAgentes)},
		{"respuestas_a_preguntas_de_agentes", ours(s.q.MisDatosRespuestasAAgentes)},
		{"notas_para_agentes", ours(s.q.MisDatosNotasParaAgentes)},
		{"recados_a_agentes", ours(s.q.MisDatosRecados)},
		{"en_que_van_tus_agentes", ours(s.q.MisDatosAvance)},
		{"gasto_de_tokens", ours(s.q.MisDatosGastoDeTokens)},
		{"intentos_de_la_cola", ours(s.q.MisDatosIntentosDeCola)},
		{"tareas_de_la_cola_terminadas", ours(s.q.MisDatosTareasTerminadas)},
		{"tareas_que_pediste", ours(s.q.MisDatosTareasPedidas)},
		{"revisiones_de_cambios", ours(s.q.MisDatosRevisiones)},
		{"veredictos_de_propuestas", ours(s.q.MisDatosVeredictos)},
		{"notas_de_incidentes", ours(s.q.MisDatosNotasDeIncidente)},
		{"despliegues", ours(s.q.MisDatosDespliegues)},
		{"reportes_que_enviaste", mine(s.q.MisDatosReportes)},
		{"retiradas_y_apelaciones", mine(s.q.MisDatosRetiradas)},
		{"sanciones_y_apelaciones", mine(s.q.MisDatosSanciones)},
		{"actividad_de_seguridad", ours(s.q.MisDatosActividad)},
		{"paginas_de_wiki", ours(s.q.MisDatosWiki)},
		{"imagenes_de_wiki", ours(s.q.MisDatosImagenesDeWiki)},
		{"titulos_de_capitulo", ours(s.q.MisDatosTitulosDeCapitulo)},
		{"sugerencias_a_la_wiki", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'numero', number, 'titulo', title,
				'texto', body, 'motivo', note, 'estado', state, 'respuesta', reason, 'escrita', created_at, 'resuelta', decided_at) ORDER BY created_at), '[]')
				FROM wiki_suggestions WHERE author_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"reacciones", ours(s.q.MisDatosReacciones)},
		{"votos", ours(s.q.MisDatosVotos)},
		{"invitaciones_recibidas", mine(s.q.MisDatosInvitaciones)},
		{"enlaces_de_invitacion_que_usaste", mine(s.q.MisDatosEnlacesUsados)},
		{"asignaciones", ours(s.q.MisDatosAsignaciones)},
		{"imagenes_en_issues", ours(s.q.MisDatosImagenesDeIssues)},
		{"archivos_dejados_en_pedidos", ours(s.q.MisDatosDejadoEnPedidos)},
		{"pruebas_de_pedidos", ours(s.q.MisDatosPruebasDePedidos)},
		{"temas_que_sigues", mine(s.q.MisDatosTemas)},
		{"politicas_de_ci", ours(s.q.MisDatosPoliticasDeCI)},
		{"cuentas_que_trajiste", mine(s.q.MisDatosCuentasTraidas)},
		{"textos_en_espera", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', project_id, 'tipo', kind, 'titulo', title,
				'texto', body, 'estado', state, 'motivo', note, 'escrito', created_at, 'decidido', decided_at) ORDER BY created_at), '[]')
				FROM held_contributions WHERE author_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
		{"paquetes_publicados", func() ([]byte, error) {
			var raw []byte
			err := s.pool.QueryRow(all, `SELECT coalesce(json_agg(json_build_object('proyecto_id', k.project_id, 'titulo', k.format || '/' || k.name,
				'version', v.version, 'publicada', v.published_at, 'retirada', v.retracted_at) ORDER BY v.published_at), '[]')
				FROM package_versions v JOIN packages k ON k.id = v.package_id WHERE v.published_by_id = ANY($1)`, ids).Scan(&raw)
			return raw, err
		}},
	}
	sections = append(sections, s.misDatosComunidad(all, me, ids)...)
	sections = append(sections, s.misDatosObra(all, ids)...)
	rows := map[string][]map[string]any{}
	referenced := map[uuid.UUID]bool{}
	for _, sec := range sections {
		raw, err := sec.read()
		if err != nil {
			return nil, err
		}
		var list []map[string]any
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, err
		}
		for _, row := range list {
			if id, ok := projectRef(row); ok {
				referenced[id] = true
			}
		}
		rows[sec.key] = list
	}

	// El nombre de un proyecto ajeno solo sale si la persona todavía puede leerlo: lo que escribió es suyo, lo demás no.
	var wanted []uuid.UUID
	for id := range referenced {
		wanted = append(wanted, id)
	}
	found, err := s.q.ProyectosPorID(all, wanted)
	if err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	closed := map[uuid.UUID]bool{}
	for _, f := range found {
		if f.Project.QuarantinedAt.Valid {
			closed[f.Project.ID] = true
		}
		if s.az.Can(rls.WithOrg(ctx, f.Project.OrgID), c.Actor, authz.ProjectRead, authz.ProjectRes(f.Project)) {
			names[f.Project.ID] = f.OrgSlug + "/" + f.Project.Slug
		}
	}
	out := MyData{}
	for key, list := range rows {
		kept := list[:0]
		for _, row := range list {
			mine := row["solo_tuyo"] == true
			delete(row, "solo_tuyo")
			id, ok := projectRef(row)
			if !ok {
				kept = append(kept, row)
				continue
			}
			// De un proyecto en cuarentena no sale ni la fila: está cerrado hasta que la administración decida.
			if closed[id] {
				continue
			}
			if names[id] == "" {
				withhold(row, mine)
			}
			delete(row, "proyecto_id")
			if name := names[id]; name != "" {
				row["proyecto"] = name
			} else {
				row["proyecto"] = textos.OrgDProjectNoAccess.T(ctx)
			}
			kept = append(kept, row)
		}
		out[key] = kept
	}

	owned, err := s.q.MisProyectos(all, me)
	if err != nil {
		return nil, err
	}
	projects := []MyProject{}
	for _, o := range owned {
		if o.Project.QuarantinedAt.Valid {
			continue
		}
		name := o.OrgSlug + "/" + o.Project.Slug
		projects = append(projects, MyProject{Name: name, Title: o.Project.Name, Description: o.Project.Description, Visibility: o.Project.Visibility,
			Page: base + "/" + name, Code: base + "/" + name + "/descargar/punta.zip", Export: base + "/" + name + "/ajustes/exportar"})
	}
	out["tus_proyectos"] = projects
	out["acerca_de_este_archivo"] = textos.OrgDAboutFile.T(ctx, c.Actor.Handle, base)

	err = s.tx(all, nil, func(q *store.Queries) error {
		return audit.Write(all, q, audit.Event{Action: audit.AccountExported, ResourceKind: "user", ResourceID: c.Actor.Handle, IP: c.IP}.By(c.Actor))
	})
	return out, err
}

// withhold deja de una fila de un proyecto que la persona ya no puede leer la referencia, las fechas y lo que escribió ella
// sola (docs/CUENTAS-Y-PERMISOS.md, «Tus datos»): ni textos que otra persona haya podido tocar ni lo que pasó después.
func withhold(row map[string]any, mine bool) {
	if !mine {
		delete(row, "texto")
		delete(row, "titulo")
	}
	for _, key := range []string{"estado", "archivo", "linea", "nota"} {
		delete(row, key)
	}
}

func projectRef(row map[string]any) (uuid.UUID, bool) {
	raw, ok := row["proyecto_id"].(string)
	if !ok {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw)
	return id, err == nil
}
