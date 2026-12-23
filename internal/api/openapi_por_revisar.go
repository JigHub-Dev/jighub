package api

import "jighub/internal/authz"

// Documentación OpenAPI de la cola de revisión (por_revisar.go).

func init() {
	docs["GET /api/v1/user/review-queue"] = opDoc{Tag: tProps, Summary: "Qué te toca revisar, por orden", Perm: authz.UserRead, Resp: reviewQueueJSON{},
		Query: []Param{{Name: "only", In: "query", Type: "string", Desc: "Solo un motivo: `aprobacion`, `despliegue`, `cambios_tras_veto`, `pedida`, `cambio`, `desde_mi_revision` o `puedes_unir`; con `scope=all` no hay `puedes_unir` y sí `pregunta`, `siguio_sin_respuesta`, `retenido`, `guion`, `freno`, `intentos`, `sin_agente`, `pasado`, `atascado`, `ofrecimiento`, `sugerencia`, `reporte` y `apelacion`. `counts` sigue siendo el de la cola entera."},
			{Name: "scope", In: "query", Type: "string", Enum: []string{"all"}, Desc: "`all`: todo lo que espera por ti y puedes resolver, lo que lleva más tiempo parado primero."}},
		Desc: "Lo que espera por quien lleva el token en los proyectos que puede leer, lo que más urge primero (`rank`): aprobaciones de zona que puede decidir (solo personas), propuestas donde pidió cambios y hay versión nueva, revisiones de propuestas y de cambios `@N` que le pidieron, propuestas que cambiaron desde que las revisó y las que puede unir. Dentro de cada motivo, lo que lleva más esperando. Hasta 200 filas (`truncated`). Un token de agente ve la cola del agente."}
	docs["DELETE "+projectGroup+"/review-queue"] = opDoc{Tag: tProps, Summary: "Quitarme de una revisión que no me toca", Perm: authz.ProjectComment, NoContent: true,
		Query: []Param{{Name: "proposal", In: "query", Type: "integer", Desc: "La propuesta."}, {Name: "change", In: "query", Type: "integer", Desc: "O el cambio `@N`."}},
		Desc:  "Quita la petición de revisión hecha a quien lleva el token, y ninguna otra. 404 si no tenía ninguna ahí."}
}
