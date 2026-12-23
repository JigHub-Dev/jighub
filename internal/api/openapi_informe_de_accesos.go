package api

import (
	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Documentación OpenAPI del informe «Quién puede qué» (informe_de_accesos.go).
func init() {
	format := Param{Name: "format", In: "query", Type: "string", Desc: "`json` (por omisión) o `csv`: una línea por cada origen de cada permiso."}
	docs["GET /api/v1/orgs/{org}/access-report"] = opDoc{Tag: tOrgs, Summary: "Quién puede qué en la organización", Perm: authz.OrgAccessReport, Resp: accounts.AccessReport{},
		Query: []Param{{Name: "project", In: "query", Type: "string", Desc: "Todos los que pueden algo en ese proyecto."},
			{Name: "account", In: "query", Type: "string", Desc: "Todo lo de esa cuenta. No se combina con `project`."}, format},
		Desc: "Solo quien administra la organización (con un token, el permiso se marca). Cada fila dice el rol de hoy y de dónde le viene. Bajarlo queda en la auditoría."}
	docs["GET /api/v1/projects/{org}/{project}/access-report"] = opDoc{Tag: tProys, Summary: "Quién puede qué en el proyecto", Perm: authz.ProjectAccessReport, Resp: accounts.AccessReport{},
		Query: []Param{format}, Desc: "Solo quien administra el proyecto (con un token, el permiso se marca). En un proyecto público no se enumera a quien solo lo lee por ser público."}
	docs["GET /api/v1/user/access-report"] = opDoc{Tag: tCuenta, Summary: "Lo que puedes tú, o un agente tuyo", Perm: authz.UserRead, Resp: accounts.AccessReport{},
		Query: []Param{{Name: "agent", In: "query", Type: "string", Desc: "Un agente del que respondes."}, format},
		Desc:  "Solo sale lo que esta petición puede abrir; `hidden` cuenta lo demás."}
}
