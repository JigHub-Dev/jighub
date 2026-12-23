package api

import "jighub/internal/authz"

// Documentación OpenAPI de las métricas de despliegue (despliegues_metricas.go).
func init() {
	docs["GET /api/v1/projects/{org}/{project}/environments/{name}/metrics"] = opDoc{Tag: tDeployments, Summary: "Métricas de despliegue de un entorno", Perm: authz.ProjectRead,
		Resp: deploymentStatsJSON{}, Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Ventana en días, de 1 a 365; 30 si no se dice."}},
		Desc: "Despliegues correctos y por semana, fallidos y vueltas atrás, y la mediana de lo que tarda un cambio en llegar. Solo para quien pertenece al proyecto."}
}
