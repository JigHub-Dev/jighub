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
			Query: []Param{{Name: "from", In: "query", Type: "integer", Desc: "`@N` de partida; por omisión, lo que tiene el entorno (0 si nada)."}, {Name: "to", In: "query", Type: "integer", Desc: "`@N` de llegada; por omisión, la punta."},
				{Name: "deployment", In: "query", Type: "string", Desc: "Identificador de un despliegue del entorno: lo que subió con él (manda sobre `from` y `to`)."}},
			Desc: "Los cambios entre los dos `@N` por tarea, los issues que corrigen, lo que se retira por una reversión `before`, lo que mirar antes de subir (migraciones, ajustes nuevos, cómo se levanta, incompatibles) y `text`, el resumen en Markdown para pegar."},
		"GET /api/v1/orgs/{org}/environments": {Tag: tDeployments, Summary: "Entornos de una organización", Perm: authz.ProjectRead, List: true, Resp: orgEnvironmentJSON{},
			Query: paged(),
			Desc:  "Qué `@N` hay en cada entorno de los proyectos que puedes ver, con lo que espera visto bueno, lo que está en curso y los bloqueos; `deployed_at` dice cuándo se puso y `trunk_tip` la punta del tronco principal, para ver lo atrasado."},
		"GET " + g + "/environments/{name}/check": {Tag: tDeployments, Summary: "Qué pasaría al pedir un despliegue", Perm: authz.ProjectRead, Resp: deployCheckJSON{},
			Query: []Param{{Name: "tx", In: "query", Type: "integer", Desc: "El `@N` que se desplegaría."}, {Name: "release", In: "query", Type: "string", Desc: "En vez de `tx`, la etiqueta de una versión publicada o `latest`."}},
			Desc:  "Sin apuntar nada: si el pedido se admitiría (y si no, por qué), cuántos vistos buenos haría falta y por qué no podría empezar todavía."},
		"POST " + g + "/environments/{name}/lock": {Tag: tDeployments, Summary: "Bloquear un entorno", Perm: authz.ProjectDeploy, Body: environmentLockIn{}, Resp: environmentLockJSON{},
			Desc: "Mientras esté bloqueado no empieza ningún despliegue, salvo la vuelta atrás; saltar una espera no lo salta. `reason` es obligatorio. 409 si ya estaba bloqueado."},
		"POST " + g + "/environments/{name}/unlock": {Tag: tDeployments, Summary: "Desbloquear un entorno", Perm: authz.ProjectDeploy, Resp: environmentLockJSON{},
			Desc: "Sin cuerpo. Con un token solo lo quita quien lo puso; en la web, además, quien pueda desplegar ahí o ajustar el proyecto."},
		"POST " + g + "/environments/{name}/rollback": {Tag: tDeployments, Summary: "Pedir la vuelta atrás de un entorno", Perm: authz.ProjectDeploy, Resp: deploymentJSON{}, Status: 201,
			Desc: "Apunta un pedido del `@N` correcto anterior al que tiene el entorno, sin cuerpo; lo aplica el guion de quien despliega. Con visto bueno queda `pedido`. 409 si no hay a cuál volver o ya está pedido."},
		"GET " + g + "/deployments": {Tag: tDeployments, Summary: "Historial de despliegues", Perm: authz.ProjectRead, List: true, Resp: deploymentJSON{},
			Query: paged(Param{Name: "environment", In: "query", Type: "string", Desc: "Solo los de ese entorno."}),
			Desc:  "El más nuevo primero, 50 por página como mucho."},
		"GET " + g + "/deployments/approvals": {Tag: tDeployments, Summary: "Historial de decisiones sobre despliegues", Perm: authz.ProjectRead, List: true, Resp: deploymentDecisionJSON{},
			Query: paged(Param{Name: "environment", In: "query", Type: "string", Desc: "Solo las de ese entorno."}, Param{Name: "format", In: "query", Type: "string", Desc: "`json` (por omisión) o `csv`, que las baja enteras (hasta 5000)."}),
			Desc:  "Vistos buenos, rechazos, esperas saltadas, pedidos caducados y sustituidos, lo más nuevo primero. Para llevárselo a una auditoría: `format=csv`."},
		"POST " + g + "/deployments": {Tag: tDeployments, Summary: "Pedir o apuntar un despliegue", Perm: authz.ProjectDeploy, Body: deploymentIn{}, Resp: deploymentJSON{}, Status: 201,
			Desc: "`tx` es un `@N` del tronco principal; en su lugar vale `release`, la etiqueta de una versión publicada, sin retirar y de principal (o `latest`). Queda `pedido` si el entorno pide visto bueno y `autorizado` si no. Un entorno con `verified_only` da 422 con un `@N` sin verificar. Como mucho 500 por proyecto y día."},
		"GET " + g + "/deployments/{id}": {Tag: tDeployments, Summary: "Un despliegue y sus cambios de estado", Perm: authz.ProjectRead, Resp: deploymentJSON{}},
		"POST " + g + "/deployments/{id}/status": {Tag: tDeployments, Summary: "Cambiar el estado", Perm: authz.ProjectDeploy, Body: deploymentStatusIn{}, Resp: deploymentJSON{},
			Desc: "`en_curso` solo desde `autorizado`; `correcto` y `fallido` desde `autorizado` o `en_curso`; `cancelado` desde cualquiera abierto. 409 si ya no está en ese estado, y 409 `waiting` mientras deba esperar (espera programada, ventana o congelación)."},
		"POST " + g + "/deployments/{id}/approve": {Tag: tDeployments, Summary: "El visto bueno se da en la web", Perm: authz.ProjectApprove,
			Desc: "Siempre `403 approve_on_web`: el visto bueno lo da una persona en la web, con su sesión. Ningún token aprueba."},
		"POST " + g + "/deployments/{id}/reject": {Tag: tDeployments, Summary: "El rechazo se da en la web", Perm: authz.ProjectApprove,
			Desc: "Siempre `403 approve_on_web`, como aprobar."},
	} {
		docs[k] = v
	}
}
