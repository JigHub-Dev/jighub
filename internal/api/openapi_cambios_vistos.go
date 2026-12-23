package api

import "jighub/internal/authz"

// Documentación OpenAPI de los archivos vistos de un @N (cambios_vistos.go).

func init() {
	docs["GET "+projectGroup+"/changes/{tx}/viewed"] = opDoc{Tag: tTronco, Summary: "Qué archivos de un cambio marcaste como vistos", Perm: authz.ProjectRead, Resp: changeViewedJSON{},
		Desc: "Los archivos del `@N` con `viewed` de quien pregunta, las mismas marcas que la pestaña Archivos de la web. Es personal y pide identificarse."}
	docs["PUT "+projectGroup+"/changes/{tx}/viewed"] = opDoc{Tag: tTronco, Summary: "Marcar archivos de un cambio como vistos", Perm: authz.ProjectComment, Body: changeViewedIn{}, Resp: changeViewedJSON{},
		Desc: "Marca `paths` (o todos con `all`) como vistos; con `viewed: false` los desmarca. Marcar una ruta que el cambio no toca no marca ninguna (422). No avisa a nadie ni cuenta como revisión."}
}
