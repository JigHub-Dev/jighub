package api

import "jighub/internal/authz"

// Documentación OpenAPI de los proyectos en rojo (proyectos_en_rojo.go).

func init() {
	docs["GET /api/v1/user/red-projects"] = opDoc{Tag: tCuenta, Summary: "Proyectos en rojo", Perm: authz.ProjectRead, List: true, Resp: redProjectJSON{},
		Query: paged(Param{Name: "org", In: "query", Type: "string", Desc: "Los que puedes ver de esa organización. Sin él, aquellos de los que eres miembro."}),
		Desc:  "Los proyectos cuya última corrida del verificador que jighub observó falló, el que lleva más tiempo primero, con desde cuándo (`red_since`), el `@N` que cubrió (`tip`) y el último verde. Sin archivados. Un proyecto sin corridas no sale."}
}
