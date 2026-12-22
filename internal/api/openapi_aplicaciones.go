package api

import "jighub/internal/authz"

const tApps = "Aplicaciones"

func init() {
	tagDescs = append(tagDescs, struct{ Tag, Desc string }{tApps, "El directorio de aplicaciones y lo instalado. Solo lectura: instalar y quitar se hacen en la web."})
	for k, v := range map[string]opDoc{
		"GET /api/v1/apps": {Tag: tApps, Summary: "Directorio de aplicaciones", Public: true, List: true, Resp: appJSON{},
			Query: paged(Param{Name: "q", In: "query", Type: "string", Desc: "Texto a buscar en el nombre y la ficha."},
				Param{Name: "category", In: "query", Type: "string", Desc: "Una categoría.", Enum: []string{"agentes", "ci", "revision", "planificacion", "avisos", "seguridad", "otras"}}),
			Desc: "Las fichas publicadas, por nombre (como mucho 300). No hay cifras de instalaciones ni opiniones."},
		"GET /api/v1/apps/{client}": {Tag: tApps, Summary: "Ficha de una aplicación", Public: true, Resp: appJSON{},
			Desc: "Lo que no está publicado responde 404."},
		"GET /api/v1/user/apps": {Tag: tApps, Summary: "Tus aplicaciones instaladas", Perm: authz.UserRead, List: true, Resp: installedAppJSON{}, Query: paged(),
			Desc: "Las instaladas en tu cuenta."},
		"GET /api/v1/orgs/{org}/apps": {Tag: tApps, Summary: "Aplicaciones de una organización", Perm: authz.OrgRead, List: true, Resp: installedAppJSON{}, Query: paged(),
			Desc: "Instaladas, aprobadas, quitadas y las que autorizaron sus miembros. Solo una dueña, con un token sin límite de proyectos (403 para los demás)."},
	} {
		docs[k] = v
	}
}
