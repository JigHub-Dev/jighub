package api

import (
	"jighub/internal/authz"
	"jighub/internal/roadmap"
)

func init() {
	docs["GET "+projectGroup+"/roadmap"] = opDoc{Tag: tIssues, Summary: "Hoja de ruta del proyecto", Public: true, Perm: authz.ProjectRead, Resp: roadmap.Roadmap{},
		Desc: "Los hitos en el tiempo (`overdue`, `upcoming` por mes, `undated`) con su avance y, si hubo cierres en las últimas cuatro semanas, `forecast_on` (cuándo quedaría sin abiertas a ese ritmo) y `late` (después de su fecha); en `delivered`, las versiones publicadas con su `@N`, cuántos cambios y tareas llevan y los hitos cerrados; en `pending`, lo que entró en el tronco desde la última versión. Con los issues apagados salen solo las versiones. `truncated` dice que un tope dejó algo fuera."}
	docs["GET /api/v1/orgs/{org}/roadmap"] = opDoc{Tag: tOrgs, Summary: "Hoja de ruta de la organización", Public: true, Perm: authz.ProjectRead, Resp: roadmap.Roadmap{},
		Desc: "Igual que la de un proyecto, juntando hasta 60 proyectos sin archivar que quien llama puede leer (sin token, los públicos). No trae `pending` ni `task_names`, y lleva 5 versiones por proyecto."}
}
