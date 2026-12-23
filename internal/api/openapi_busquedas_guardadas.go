package api

import "jighub/internal/authz"

// Documentación OpenAPI de las búsquedas guardadas (busquedas_guardadas.go).
func init() {
	for k, v := range map[string]opDoc{
		"GET /api/v1/user/saved-searches": {Tag: tCommunity, Summary: "Tus búsquedas guardadas", Perm: authz.UserCommunity, Resp: savedSearchListJSON{},
			Desc: "Solo personas: un agente recibe 403."},
		"POST /api/v1/user/saved-searches": {Tag: tCommunity, Summary: "Guardar una búsqueda de código", Perm: authz.UserCommunity, Body: savedSearchIn{}, Resp: savedSearchJSON{}, Status: 201,
			Desc: "Como `GET /api/v1/search/code`. Te llega un aviso cuando aparece algo nuevo en un proyecto que puedes leer; lo que ya hay no avisa. Hasta 20. Solo personas. Un token limitado a unos proyectos solo ve, guarda y quita las que se ciñen a ellos (`proyecto:organización/nombre`); otra, al guardarla, da 403. Guardada con un token, los avisos no alcanzan más que él; si se revoca o vence, queda apagada (`off`) hasta que la guardes otra vez."},
		"DELETE /api/v1/user/saved-searches/{id}": {Tag: tCommunity, Summary: "Quitar una búsqueda guardada", Perm: authz.UserCommunity, NoContent: true},
	} {
		docs[k] = v
	}
}
