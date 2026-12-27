package api

import "jighub/internal/authz"

// Documentación OpenAPI de exportar e importar issues (issues_archivo.go).

func init() {
	e, i := projectGroup+"/issue-exports", projectGroup+"/issue-imports"
	const who = " Con el permiso marcado: el token personal de quien mantiene el proyecto, la sesión de `jh` o el token de su agente " +
		"(también por `/mcp`); los de CI y aplicaciones OAuth reciben 403."
	for k, v := range map[string]opDoc{
		"POST " + e: {Tag: tIssues, Summary: "Pedir la exportación de los issues", Perm: authz.IssuesExport, Resp: issueExportJSON{}, Status: 201,
			Query: []Param{{Name: "images", In: "query", Type: "boolean", Desc: "`false`: el archivo no lleva imágenes (también lo lee una instalación que no las conozca)."}},
			Desc:  "Se prepara en segundo plano: pregunta por ella hasta que `state` sea `ready`. Lleva lo que tu cuenta ve en ese proyecto, también lo oculto por moderación. Una por proyecto y persona a la vez (409 `busy`). Vale en un proyecto archivado." + who},
		"GET " + e: {Tag: tIssues, Summary: "Tus exportaciones", Perm: authz.IssuesExport, List: true, Resp: issueExportJSON{}, Query: paged(),
			Desc: "Las diez últimas que pediste tú." + who},
		"GET " + e + "/{id}": {Tag: tIssues, Summary: "Una exportación tuya", Perm: authz.IssuesExport, Resp: issueExportJSON{},
			Desc: "La de otra persona responde 404." + who},
		"GET " + e + "/{id}/file": {Tag: tIssues, Summary: "Descargar una exportación", Perm: authz.IssuesExport, Download: "application/zip",
			Desc: "El zip, con `Range` admitido. Caduca a las 24 horas, y antes si se borra u oculta algo de lo que lleva. 409 `not_ready`; 403 `lost_access` si ya no ves todo lo que nombra. Cada descarga queda en la auditoría." + who},
		"POST " + i: {Tag: tIssues, Summary: "Subir un archivo de issues", Perm: authz.IssuesImport, Upload: "application/zip", Resp: issueImportJSON{}, Status: 201,
			Desc: "El cuerpo es el zip tal cual (hasta 256 MiB), sin formulario; con otro `Content-Type`, 415. Se comprueba en segundo plano y no escribe nada hasta que lo confirmas. El proyecto no puede tener issues (409 `not_empty`) ni otro archivo en curso (409 `busy`)." + who},
		"GET " + i: {Tag: tIssues, Summary: "Archivos de issues subidos", Perm: authz.IssuesImport, List: true, Resp: issueImportJSON{}, Query: paged(),
			Desc: "Los diez últimos del proyecto." + who},
		"GET " + i + "/{id}": {Tag: tIssues, Summary: "Un archivo de issues subido", Perm: authz.IssuesImport, Resp: issueImportJSON{}, Desc: "Con `state` `checked` ya se puede confirmar." + who},
		"POST " + i + "/{id}/assignees": {Tag: tIssues, Summary: "Enlazar con cuentas los asignados de un archivo ya importado", Perm: authz.IssuesImport, Body: issueAssignIn{}, Resp: issueAssignJSON{},
			Desc: "Lo hace la persona que subió el archivo. Solo cuentas que el proyecto ya admite como responsables; no avisa a nadie."},
		"POST " + i + "/{id}/confirm": {Tag: tIssues, Summary: "Confirmar la importación", Perm: authz.IssuesImport, Resp: issueImportJSON{},
			Desc: "Solo quien subió el archivo (404 a los demás). 409 `not_ready` si no está comprobado." + who},
		"DELETE " + i + "/{id}": {Tag: tIssues, Summary: "Descartar un archivo subido", Perm: authz.IssuesImport, NoContent: true,
			Desc: "Lo puede hacer cualquiera que mantenga el proyecto. No deshace una importación hecha." + who},
	} {
		docs[k] = v
	}
}
