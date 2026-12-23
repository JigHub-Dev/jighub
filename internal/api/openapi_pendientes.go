package api

import "jighub/internal/authz"

// Documentación OpenAPI de las conversaciones con novedades (pendientes.go).
func init() {
	docs["GET "+projectGroup+"/unseen"] = opDoc{Tag: tCommunity, Summary: "Conversaciones con comentarios nuevos", Perm: authz.ProjectRead, Resp: unreadListJSON{},
		Desc: "Las que ya visitaste y tienen comentarios de otros desde entonces, la más reciente primero (hasta 200)."}
}
