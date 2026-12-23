package api

import "jighub/internal/authz"

// Documentación OpenAPI de importar issues de otro sitio (issues_importar.go).

func init() {
	i := projectGroup + issueSourcePath
	const who = " La cuenta tiene que mantener el proyecto (vale un agente con ese rol y `project.settings`, sin pasar de quien responde por él)."
	for k, v := range map[string]opDoc{
		"POST " + i: {Tag: tIssues, Summary: "Importar issues de GitHub, GitLab, Gitea o un CSV", Perm: authz.ProjectSettings, Body: issueSourceIn{}, Resp: issueSourceJSON{}, Status: 201,
			Desc: "Corre en segundo plano: pregunta por ella hasta que `state` deje de ser `running`. Solo orígenes públicos: no admite token (400 `token_not_accepted`). Una a la vez por persona (contando sus agentes) y por proyecto (409 `busy`). Los topes son los de la web." + who},
		"POST " + i + "/preview": {Tag: tIssues, Summary: "Vista previa de un CSV", Perm: authz.ProjectSettings, Body: issueSourceIn{}, Resp: issueCSVPreviewJSON{},
			Desc: "Dice qué columnas se eligieron, qué filas no entrarían y a quién se asignaría, sin escribir nada. Conviene mirarla: una fila importada no se vuelve a tocar." + who},
		"GET " + i + "/{id}": {Tag: tIssues, Summary: "Estado de una importación", Perm: authz.ProjectSettings, Resp: issueSourceJSON{},
			Desc: "Con `id` `latest`, la más reciente del proyecto. Viven en memoria: tras reiniciar el servidor responden 404." + who},
		"DELETE " + i + "/{id}": {Tag: tIssues, Summary: "Cancelar una importación", Perm: authz.ProjectSettings, Resp: issueSourceJSON{},
			Desc: "Lo ya importado se queda." + who},
	} {
		docs[k] = v
	}
}
