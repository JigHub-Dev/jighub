package api

import "jighub/internal/authz"

// Documentación OpenAPI de «no me toca» (por_revisar.go).

func init() {
	docs["DELETE "+projectGroup+"/review-queue"] = opDoc{Tag: tProps, Summary: "Quitarme de una revisión que no me toca", Perm: authz.ProjectComment, NoContent: true,
		Query: []Param{{Name: "proposal", In: "query", Type: "integer", Desc: "La propuesta."}, {Name: "change", In: "query", Type: "integer", Desc: "O el cambio `@N`."}},
		Desc:  "Quita la petición de revisión hecha a quien lleva el token, y ninguna otra. 404 si no tenía ninguna ahí."}
}
