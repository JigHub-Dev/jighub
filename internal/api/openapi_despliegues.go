package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de entornos y despliegues (despliegues.go), en su propio archivo como la de los tableros.

const tDeployments = "Entornos y despliegues"

func init() {
	// La etiqueta va antes de «Referencia», que cierra la lista.
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tDeployments,
		"Qué `@N` del tronco está en cada sitio, quién lo puso y qué falta por subir. jighub no ejecuta nada: apunta, autoriza y avisa (webhook `deployment`). Un entorno protegido solo frena si el guion pregunta antes de desplegar."}, last)
	g := "/api/v1/projects/{org}/{project}"
	for k, v := range map[string]opDoc{
		"GET " + g + "/environments": {Tag: tDeployments, Summary: "Entornos y lo que hay en cada uno", Perm: authz.ProjectRead, List: true, Resp: environmentJSON{}, Query: paged(),
			Desc: "Solo para quien pertenece al proyecto o a su organización. `behind_tip` son los cambios entre lo desplegado y la punta; `behind_previous`, los que tiene el entorno anterior en el orden y este no."},
		"GET " + g + "/environments/{name}/pending": {Tag: tDeployments, Summary: "Qué sale al subir un entorno", Perm: authz.ProjectRead, Resp: shipmentJSON{},
			Query: []Param{{Name: "from", In: "query", Type: "integer", Desc: "`@N` de partida; por omisión, lo que tiene el entorno (0 si nada)."}, {Name: "to", In: "query", Type: "integer", Desc: "`@N` de llegada; por omisión, la punta."}},
			Desc:  "Los cambios entre los dos `@N` por tarea, los issues que corrigen, lo que se retira por una reversión y `text`, el resumen en Markdown para pegar."},
		"GET " + g + "/deployments": {Tag: tDeployments, Summary: "Historial de despliegues", Perm: authz.ProjectRead, List: true, Resp: deploymentJSON{},
			Query: paged(Param{Name: "environment", In: "query", Type: "string", Desc: "Solo los de ese entorno."}),
			Desc:  "El más nuevo primero, 50 por página como mucho."},
		"POST " + g + "/deployments": {Tag: tDeployments, Summary: "Pedir o apuntar un despliegue", Perm: authz.ProjectDeploy, Body: deploymentIn{}, Resp: deploymentJSON{}, Status: 201,
			Desc: "`tx` es un `@N` del tronco principal. Queda `pedido` si el entorno pide visto bueno y `autorizado` si no. Un entorno con `verified_only` da 422 con un `@N` sin verificar. Como mucho 500 por proyecto y día."},
		"GET " + g + "/deployments/{id}": {Tag: tDeployments, Summary: "Un despliegue y sus cambios de estado", Perm: authz.ProjectRead, Resp: deploymentJSON{}},
		"POST " + g + "/deployments/{id}/status": {Tag: tDeployments, Summary: "Cambiar el estado", Perm: authz.ProjectDeploy, Body: deploymentStatusIn{}, Resp: deploymentJSON{},
			Desc: "`en_curso` solo desde `autorizado`; `correcto` y `fallido` desde `autorizado` o `en_curso`; `cancelado` desde cualquiera abierto. 409 si ya no está en ese estado."},
		"POST " + g + "/deployments/{id}/approve": {Tag: tDeployments, Summary: "Dar el visto bueno", Perm: authz.ProjectApprove, Body: deploymentDecisionIn{}, Resp: deploymentJSON{},
			Desc: "Solo personas (403 a un agente), y no quien lo pidió ni quien responde del agente que lo pidió (403 `own_change`)."},
		"POST " + g + "/deployments/{id}/reject": {Tag: tDeployments, Summary: "Negar el visto bueno", Perm: authz.ProjectApprove, Body: deploymentDecisionIn{}, Resp: deploymentJSON{},
			Desc: "Las mismas condiciones que aprobar. `note` dice por qué."},
	} {
		docs[k] = v
	}
}
