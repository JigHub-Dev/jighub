package api

import "jighub/internal/authz"

// Documentación OpenAPI de las plantillas de respuesta (plantillas_respuesta.go).
func init() {
	b := "/api/v1/projects/{org}/{project}/reply-templates"
	o := "/api/v1/orgs/{org}/reply-templates"
	for k, v := range map[string]opDoc{
		"GET " + b: {Tag: tCommunity, Summary: "Plantillas de respuesta del proyecto y de su organización", Perm: authz.ProjectRead, List: true, Resp: replyTemplateJSON{},
			Query: paged(Param{Name: "number", In: "query", Type: "integer", Desc: "Para la variable `{numero}`."},
				Param{Name: "author", In: "query", Type: "string", Desc: "Para la variable `{autor}`."}),
			Desc: "Primero las del proyecto (las ve quien es miembro de él) y después las de la organización (quien es de ella). `text` trae las variables puestas."},
		"POST " + b: {Tag: tCommunity, Summary: "Crear una plantilla de respuesta del proyecto", Perm: authz.ProjectSettings, Body: savedReplyIn{}, Resp: replyTemplateJSON{}, Status: 201,
			Desc: "`title` de 1 a 60 caracteres, sin repetir en el proyecto, y `body` de 1 a 4000. Variables: `{autor}`, `{yo}`, `{proyecto}` y `{numero}`. Hasta 100 por proyecto."},
		"PATCH " + b + "/{id}":  {Tag: tCommunity, Summary: "Cambiar una plantilla de respuesta", Perm: authz.ProjectSettings, Body: savedReplyIn{}, Resp: replyTemplateJSON{}, Desc: "Lo que no mandes se queda como estaba."},
		"DELETE " + b + "/{id}": {Tag: tCommunity, Summary: "Borrar una plantilla de respuesta", Perm: authz.ProjectSettings, NoContent: true},
		"GET " + o: {Tag: tCommunity, Summary: "Plantillas de respuesta de la organización", Perm: authz.OrgRead, List: true, Resp: replyTemplateJSON{}, Query: paged(),
			Desc: "Las ve quien es de la organización; salen además en las de cada proyecto suyo."},
		"POST " + o: {Tag: tCommunity, Summary: "Crear una plantilla de respuesta de la organización", Perm: authz.OrgDefaults, Body: savedReplyIn{}, Resp: replyTemplateJSON{}, Status: 201,
			Desc: "Los mismos topes y variables que las de proyecto. Pide `org.defaults` marcado y ser dueño."},
		"PATCH " + o + "/{id}":  {Tag: tCommunity, Summary: "Cambiar una plantilla de la organización", Perm: authz.OrgDefaults, Body: savedReplyIn{}, Resp: replyTemplateJSON{}, Desc: "Lo que no mandes se queda como estaba."},
		"DELETE " + o + "/{id}": {Tag: tCommunity, Summary: "Borrar una plantilla de la organización", Perm: authz.OrgDefaults, NoContent: true},
	} {
		docs[k] = v
	}
}
