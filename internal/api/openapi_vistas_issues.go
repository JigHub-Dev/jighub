package api

import "jighub/internal/authz"

// Documentación OpenAPI de las búsquedas guardadas de issues (vistas_issues.go).
func init() {
	for k, v := range map[string]opDoc{
		"GET /api/v1/user/issue-views": {Tag: tIssues, Summary: "Tus búsquedas guardadas", Perm: authz.UserCommunity, Resp: issueViewListJSON{},
			Query: []Param{{Name: "kind", In: "query", Type: "string", Enum: []string{"issues", "discusiones", "proyectos"}, Desc: "Cuáles: las de issues (por defecto), las de discusiones o las de proyectos."}},
			Desc:  "Las de `/issues` van sobre todos los proyectos que puedes leer. Un token limitado a unos proyectos recibe 403."},
		"POST /api/v1/user/issue-views": {Tag: tIssues, Summary: "Guardar una búsqueda de issues", Perm: authz.UserCommunity, Body: issueViewIn{}, Resp: issueViewJSON{}, Status: 201,
			Desc: "`name` (1 a 60 caracteres) y `query`; `yo` es quien la use. `kind` dice de qué es y con qué sintaxis: `issues` (por defecto, `GET /api/v1/issues`), `discusiones` (`GET /api/v1/search/discussions`) o `proyectos` (`GET /api/v1/explore`). Hasta 20 de cada clase."},
		"PATCH /api/v1/user/issue-views/{id}":  {Tag: tIssues, Summary: "Cambiar una búsqueda guardada de issues", Perm: authz.UserCommunity, Body: issueViewIn{}, Resp: issueViewJSON{}},
		"DELETE /api/v1/user/issue-views/{id}": {Tag: tIssues, Summary: "Borrar una búsqueda guardada de issues", Perm: authz.UserCommunity, NoContent: true},
	} {
		docs[k] = v
	}
}
