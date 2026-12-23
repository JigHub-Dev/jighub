package api

import "jighub/internal/authz"

// Documentación OpenAPI de borrar un comentario propio (comentarios_borrar.go).

const descCommentDelete = "Solo un comentario que escribiste tú (403 si es de otra persona). Queda marcado como borrado y su texto en el historial, como al borrarlo en la web. La descripción no se borra."

func init() {
	for k, v := range map[string]opDoc{
		"DELETE " + projectGroup + "/changes/{tx}/comments/{id}": {Tag: tConv, Summary: "Borrar tu comentario de un cambio", Perm: authz.ProjectComment, NoContent: true,
			Desc: descCommentDelete},
		"DELETE " + projectGroup + "/issues/{number}/comments/{id}": {Tag: tIssues, Summary: "Borrar tu comentario de un issue", Perm: authz.ProjectComment, NoContent: true,
			Desc: descCommentDelete},
		"DELETE " + projectGroup + "/proposals/{number}/comments/{id}": {Tag: tProps, Summary: "Borrar tu comentario de una propuesta", Perm: authz.ProjectComment, NoContent: true,
			Desc: descCommentDelete},
		"DELETE " + projectGroup + "/discussions/{number}/comments/{id}": {Tag: tDiscs, Summary: "Borrar tu comentario de una discusión", Perm: authz.ProjectComment, NoContent: true,
			Desc: descCommentDelete},
	} {
		docs[k] = v
	}
}
