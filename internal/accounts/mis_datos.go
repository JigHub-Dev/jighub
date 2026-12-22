package accounts

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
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
}

// MyData es el archivo: cada clave es una sección.
type MyData map[string]any

// Export junta los datos de quien lo pide. base es la dirección de la instalación, para los enlaces de sus proyectos.
func (s *Service) Export(ctx context.Context, c Caller, base string) (MyData, error) {
	if !c.Actor.IsHuman() {
		return nil, s.denied(ctx, c, nil, "account.export", "user", c.Actor.Handle)
	}
	all := rls.Maintenance(ctx, "lo que una persona escribió está repartido entre organizaciones; cada consulta filtra por su cuenta")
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
		{"aceptaciones_legales", mine(s.q.MisDatosAceptaciones)},
		{"organizaciones", mine(s.q.MisDatosOrganizaciones)},
		{"accesos_a_proyectos", mine(s.q.MisDatosAccesos)},
		{"agentes", mine(s.q.MisDatosAgentes)},
		{"tokens", ours(s.q.MisDatosTokens)},
		{"runners", mine(s.q.MisDatosRunners)},
		{"aplicaciones_que_registraste", mine(s.q.MisDatosAplicaciones)},
		{"aplicaciones_autorizadas", ours(s.q.MisDatosAutorizaciones)},
		{"preferencias_de_avisos", mine(s.q.MisDatosAvisos)},
		{"proyectos_que_observas", mine(s.q.MisDatosSuscripciones)},
		{"estrellas", mine(s.q.MisDatosEstrellas)},
		{"sigues_a", mine(s.q.MisDatosSigues)},
		{"cuentas_bloqueadas", mine(s.q.MisDatosBloqueos)},
		{"listas", mine(s.q.MisDatosListas)},
		{"enlaces_del_perfil", mine(s.q.MisDatosPerfil)},
		{"estado_del_perfil", mine(s.q.MisDatosEstado)},
		{"diseno_del_perfil", mine(s.q.MisDatosDiseno)},
		{"imagenes_del_diseno", mine(s.q.MisDatosDisenoImagenes)},
		{"respuestas_guardadas", mine(s.q.MisDatosRespuestas)},
		{"comentarios_y_descripciones", ours(s.q.MisDatosComentarios)},
		{"issues", ours(s.q.MisDatosIssues)},
		{"propuestas", ours(s.q.MisDatosPropuestas)},
		{"discusiones", ours(s.q.MisDatosDiscusiones)},
		{"revisiones_de_cambios", ours(s.q.MisDatosRevisiones)},
		{"notas_de_incidentes", ours(s.q.MisDatosNotasDeIncidente)},
		{"reportes_que_enviaste", mine(s.q.MisDatosReportes)},
		{"sanciones_y_apelaciones", mine(s.q.MisDatosSanciones)},
		{"actividad_de_seguridad", ours(s.q.MisDatosActividad)},
	}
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
	for _, f := range found {
		if s.az.Can(rls.WithOrg(ctx, f.Project.OrgID), c.Actor, authz.ProjectRead, authz.ProjectRes(f.Project)) {
			names[f.Project.ID] = f.OrgSlug + "/" + f.Project.Slug
		}
	}
	out := MyData{}
	for key, list := range rows {
		for _, row := range list {
			mine := row["solo_tuyo"] == true
			delete(row, "solo_tuyo")
			id, ok := projectRef(row)
			if !ok {
				continue
			}
			if names[id] == "" {
				withhold(row, mine)
			}
			delete(row, "proyecto_id")
			if name := names[id]; name != "" {
				row["proyecto"] = name
			} else {
				row["proyecto"] = "un proyecto al que ya no tienes acceso"
			}
		}
		out[key] = list
	}

	owned, err := s.q.MisProyectos(all, me)
	if err != nil {
		return nil, err
	}
	projects := []MyProject{}
	for _, o := range owned {
		name := o.OrgSlug + "/" + o.Project.Slug
		projects = append(projects, MyProject{Name: name, Title: o.Project.Name, Description: o.Project.Description, Visibility: o.Project.Visibility,
			Page: base + "/" + name, Code: base + "/" + name + "/descargar/punta.zip"})
	}
	out["tus_proyectos"] = projects
	out["acerca_de_este_archivo"] = "Datos de @" + c.Actor.Handle + " y de sus agentes. No incluye secretos, el contenido de los proyectos " +
		"ni lo que escribieron otras personas. El código de cada proyecto se descarga desde «codigo_zip» con tu sesión iniciada: trae el estado " +
		"actual, no la historia."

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
