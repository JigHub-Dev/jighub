package api

import "jighub/internal/authz"

// Documentación OpenAPI de las insignias y los feeds de un proyecto (difusion.go).

func init() {
	docs["GET "+projectGroup+"/badges"] = opDoc{Tag: tCommunity, Summary: "Insignias y feeds del proyecto", Public: true, Perm: authz.ProjectRead, Resp: outreachJSON{},
		Desc: "Las insignias SVG para el README (estado del tronco, última versión y tareas para empezar), con su imagen, su enlace y el markdown para pegar, y los feeds Atom del proyecto. Solo un proyecto que se ve sin cuenta los tiene: en los demás `public` es false y las listas van vacías."}
}
