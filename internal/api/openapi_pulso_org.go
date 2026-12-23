package api

import "jighub/internal/community"

// Documentación OpenAPI del resumen de una organización (pulso_org.go).

func init() {
	docs["GET /api/v1/orgs/{org}/pulse"] = opDoc{Tag: tCommunity, Summary: "Resumen de un periodo de una organización", Public: true, Resp: community.OrgPeriod{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Los últimos 1 a 366 días (por defecto 7). No cuenta si hay `since`."},
			{Name: "since", In: "query", Type: "string", Desc: "Fecha AAAA-MM-DD (UTC), incluida."},
			{Name: "until", In: "query", Type: "string", Desc: "Fecha AAAA-MM-DD (UTC), incluida; sin ella, hoy."},
			{Name: "format", In: "query", Type: "string", Enum: []string{"json", "csv"}, Desc: "`json` (por omisión) o `csv`, que baja solo las cifras de respuesta."}},
		Desc: "Cambios, issues, discusiones y versiones del periodo, sumados entre los proyectos de la organización que quien llama puede leer, con las cifras de cada uno que se movió (hasta 100, los de más movimiento primero). Solo cifras y versiones: los motivos y títulos están en el resumen de cada proyecto. `response_health` da, de este periodo y del anterior del mismo largo, cuánto tardó la primera respuesta a issues, discusiones y propuestas (de persona y de agente por separado), cuánto quedó sin responder, las preguntas resueltas y las cuentas nuevas que volvieron."}
}
