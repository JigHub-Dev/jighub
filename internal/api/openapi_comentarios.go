package api

import "jighub/internal/authz"

// Documentación OpenAPI de leer un comentario (comentarios_leer.go) y de borrar uno propio (comentarios_borrar.go).

const descCommentDelete = "Solo un comentario que escribiste tú (403 si es de otra persona). Queda marcado como borrado y su texto en el historial, como al borrarlo en la web. La descripción no se borra."

const descCommentGet = "Con su `ETag`: repítelo en `If-Match` al editarlo o borrarlo y, si el texto ya es otro, 412 y no se escribe nada."

func init() {
	for k, v := range map[string]opDoc{
		"GET " + projectGroup + "/changes/{tx}/comments/{id}": {Tag: tConv, Summary: "Un comentario de un cambio", Public: true, Perm: authz.ProjectRead, Resp: commentJSON{},
			Desc: descCommentGet},
		"GET " + projectGroup + "/issues/{number}/comments/{id}": {Tag: tIssues, Summary: "Un comentario de un issue", Public: true, Perm: authz.ProjectRead, Resp: commentJSON{},
			Desc: descCommentGet},
		"GET " + projectGroup + "/proposals/{number}/comments/{id}": {Tag: tProps, Summary: "Un comentario de una propuesta", Public: true, Perm: authz.ProjectRead, Resp: commentJSON{},
			Desc: descCommentGet},
		"GET " + projectGroup + "/discussions/{number}/comments/{id}": {Tag: tDiscs, Summary: "Un comentario de una discusión", Public: true, Perm: authz.ProjectRead, Resp: commentJSON{},
			Desc: descCommentGet},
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
