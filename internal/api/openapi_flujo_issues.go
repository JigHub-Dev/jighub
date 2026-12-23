package api

import "jighub/internal/authz"

// Documentación OpenAPI del flujo de issues (flujo_issues.go).

func init() {
	docs["GET "+projectGroup+"/stats/issue-flow"] = opDoc{Tag: tIssues, Summary: "El flujo de issues de un periodo", Perm: authz.ProjectRead, Resp: issueFlowJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "7, 30 o 90; 30 si no se dice."}},
		Desc: "Solo miembros (403 a quien no lo es). Cuántos se abrieron y cerraron (por motivo, por un cambio, por personas o por agentes) y cuántas veces se " +
			"reabrió algo; lo que sigue abierto, sin responsable y por antigüedad; mediana y p90 en segundos de abierto a resuelto y de abierto a la primera " +
			"respuesta de otro; quién cerró más y las semanas (lunes, UTC). Lo cerrado es lo que se cerró en el periodo y sigue cerrado. Con los issues " +
			"apagados, todo en cero."}
}
