package api

import (
	"jighub/internal/authz"
	"jighub/internal/community"
)

// Documentación OpenAPI del pulso de un proyecto (pulso_*.go).

func init() {
	docs["GET "+projectGroup+"/contributors"] = opDoc{Tag: tCommunity, Summary: "Quién contribuye", Public: true, Perm: authz.ProjectRead, Resp: contributorsJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Los últimos tantos días (por defecto 90); 0, desde siempre."}},
		Desc:  "Las personas y los agentes que en el periodo escribieron cambios que siguen en el tronco, revisaron, abrieron issues o discusiones o respondieron preguntas, con quién responde por cada agente. Van por orden alfabético y no se cuenta cuánto hizo nadie. `unnamed` son las cuentas que no publican su perfil (un miembro del proyecto sí ve a los agentes). No salen quienes están bloqueados aquí ni quienes tienen un bloqueo con quien pregunta."}
	docs["GET "+projectGroup+"/pulse"] = opDoc{Tag: tCommunity, Summary: "Resumen de un periodo", Public: true, Perm: authz.ProjectRead, Resp: community.Period{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Los últimos 1 a 366 días (por defecto 7). No cuenta si hay `since`."},
			{Name: "since", In: "query", Type: "string", Desc: "Fecha AAAA-MM-DD (UTC), incluida."},
			{Name: "until", In: "query", Type: "string", Desc: "Fecha AAAA-MM-DD (UTC), incluida; sin ella, hoy."},
			{Name: "format", In: "query", Type: "string", Enum: []string{"json", "csv"}, Desc: "`json` (por omisión) o `csv`, que baja solo las cifras de respuesta."}},
		Desc: "Lo que entró y quedó en verde (con su lista), lo que aún no se probó y lo revertido; issues y discusiones abiertas y cerradas; versiones publicadas; y quién ayuda por primera vez. Lo que la moderación ocultó no se nombra, y las listas de una sección apagada faltan. `response_health` da, de este periodo y del anterior del mismo largo, cuánto tardó la primera respuesta a issues, discusiones y propuestas (de persona y de agente por separado), cuánto quedó sin responder, las preguntas resueltas y las cuentas nuevas que volvieron."}
	docs["GET "+projectGroup+"/maintainers"] = opDoc{Tag: tCommunity, Summary: "A quién preguntar por cada parte", Public: true, Perm: authz.ProjectRead, Resp: community.ProjectAreas{},
		Desc: "Las reglas de `CODEOWNERS` de la punta, en el orden del archivo (manda la de más abajo), con sus responsables; `maintainers`, las personas que mantienen el proyecto, solo sale para quien tiene permiso en él. Para una sola ruta, `path-owners`."}
}
