package api

import "jighub/internal/authz"

// Documentación OpenAPI de los archivos vistos (propuestas_vistos.go).

func init() {
	docs["GET "+projectGroup+"/proposals/{number}/viewed"] = opDoc{Tag: tProps, Summary: "Qué archivos de una propuesta marcaste como vistos", Perm: authz.ProjectRead, Resp: viewedFilesJSON{},
		Query: []Param{{Name: "version", In: "query", Type: "integer", Desc: "La versión que se mira; sin ella, la actual."}},
		Desc:  "Los archivos de la versión con `viewed` de quien pregunta. Un archivo que una versión posterior cambió vuelve a `false` solo. Es personal y pide identificarse."}
	docs["PUT "+projectGroup+"/proposals/{number}/viewed"] = opDoc{Tag: tProps, Summary: "Marcar archivos como vistos", Perm: authz.ProjectComment, Body: viewedFilesIn{}, Resp: viewedFilesJSON{},
		Desc: "Marca `paths` (o todos con `all`) como vistos en `version`; con `viewed: false` los desmarca. Marcar una ruta que la versión no toca no marca ninguna (422). No avisa a nadie ni cuenta como revisión."}
}
