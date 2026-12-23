package api

import "jighub/internal/authz"

// Documentación OpenAPI de «Avisarme» y de los reportes de seguridad privados (avisos.go).
func init() {
	p := projectGroup
	const perm = authz.ProjectSecurityReports
	for k, v := range map[string]opDoc{
		"GET " + p + "/release-watch": {Tag: tCommunity, Summary: "Qué avisos de versiones y marcadores tienes", Perm: authz.ProjectRead, Resp: releaseWatchJSON{},
			Desc: "Solo personas: un agente recibe 403."},
		"GET /api/v1/user/release-watches": {Tag: tCommunity, Summary: "Las versiones y marcadores que vigilas en todos tus proyectos", Perm: authz.UserRead, List: true, Resp: myReleaseWatchJSON{}, Query: paged(),
			Desc: "Solo los proyectos que el token puede leer, por nombre. Solo personas."},
		"PUT " + p + "/release-watch": {Tag: tCommunity, Summary: "Pedir avisos de versiones y marcadores", Perm: authz.ProjectComment, Body: releaseWatchIn{}, Resp: releaseWatchJSON{},
			Desc: "Deja exactamente lo que mandes. `markers` son nombres de marcadores móviles. Solo personas."},
		"GET /api/v1/user/watches": {Tag: tCommunity, Summary: "Las rutas, funciones y líneas que sigues en todos tus proyectos", Perm: authz.UserRead, Resp: myWatchesJSON{},
			Desc: "De un proyecto que ya no puedes leer solo sale el identificador (`hidden`). Solo personas."},
		"DELETE /api/v1/user/watches/{id}": {Tag: tCommunity, Summary: "Dejar de seguir una ruta, función o líneas", Perm: authz.UserNotifications, NoContent: true,
			Desc: "Vale también para lo de un proyecto que ya no puedes leer. Solo personas."},
		"GET " + p + "/code-watch": {Tag: tCommunity, Summary: "Qué funciones y líneas sigues", Perm: authz.ProjectRead, Resp: codeWatchListJSON{},
			Desc: "Solo personas: un agente recibe 403."},
		"POST " + p + "/code-watch": {Tag: tCommunity, Summary: "Seguir una función o unas líneas", Perm: authz.ProjectComment, Body: codeWatchIn{}, Resp: codeWatchJSON{}, Status: 201,
			Desc: "`path` y `symbol` (una función o un tipo, «nombre» o «Tipo.nombre») o `from_line` y `to_line`. Cuando un cambio del tronco principal lo modifica o lo mueve a otro archivo llega un aviso; si deja de poder seguirse, avisa cualquier cambio del archivo y lo dice. Con `with_users` (solo con `symbol`) el aviso nombra quién la usa en los proyectos que lees. Hasta 20 por proyecto. Solo personas."},
		"DELETE " + p + "/code-watch/{id}": {Tag: tCommunity, Summary: "Dejar de seguir una función o unas líneas", Perm: authz.ProjectComment, NoContent: true},
		"GET " + p + "/path-watch": {Tag: tCommunity, Summary: "Qué archivos y carpetas sigues", Perm: authz.ProjectRead, Resp: pathWatchJSON{},
			Desc: "Solo personas: un agente recibe 403."},
		"PUT " + p + "/path-watch": {Tag: tCommunity, Summary: "Seguir archivos y carpetas", Perm: authz.ProjectComment, Body: pathWatchJSON{}, Resp: pathWatchJSON{},
			Desc: "Deja exactamente las rutas que mandes (hasta 20). Cuando un cambio del tronco principal toca una, te llega un aviso. Solo personas."},
		"GET " + p + "/security-reports": {Tag: tCommunity, Summary: "Reportes de seguridad", Public: true, List: true, Resp: securityReportJSON{}, Query: paged(),
			Desc: "Con `project.security_reports` ves además los tuyos y, si mantienes, todos. Sin él, solo los avisos publicados."},
		"GET " + p + "/security-reports/{id}": {Tag: tCommunity, Summary: "Un reporte de seguridad", Public: true, Resp: securityReportJSON{},
			Desc: "404 si no existe o no lo puedes ver."},
		"POST " + p + "/security-reports": {Tag: tCommunity, Summary: "Reportar un fallo en privado", Perm: perm, Body: securityReportIn{}, Resp: securityReportJSON{}, Status: 201,
			Desc: "Solo personas. `project.security_reports` no lo incluye ningún otro permiso."},
		"POST " + p + "/security-reports/{id}/messages": {Tag: tCommunity, Summary: "Escribir en un reporte", Perm: perm, Body: textIn{}, Resp: securityReportJSON{}},
		"POST " + p + "/security-reports/{id}/state": {Tag: tCommunity, Summary: "Aceptar, descartar o reabrir un reporte", Perm: perm, Body: securityStateIn{}, Resp: securityReportJSON{},
			Desc: "Solo quien mantiene. Descartar pide `note`."},
		"POST " + p + "/security-reports/{id}/publish": {Tag: tCommunity, Summary: "Publicar el aviso", Perm: perm, Body: securityPublishIn{}, Resp: securityReportJSON{},
			Desc: "Solo quien mantiene, con el reporte aceptado o ya publicado."},
		"POST " + p + "/security-reports/{id}/withdraw": {Tag: tCommunity, Summary: "Retirar el aviso", Perm: perm, Resp: securityReportJSON{}},
		"DELETE " + p + "/security-reports/{id}":        {Tag: tCommunity, Summary: "Borrar un reporte", Perm: perm, NoContent: true, Desc: "Solo quien mantiene. No se recupera."},
	} {
		docs[k] = v
	}
}
