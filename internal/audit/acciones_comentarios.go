package audit

// CommentDelete: alguien borró con un token un comentario que escribió (api/comentarios_borrar.go). El borrado es el de la web: queda
// marcado y el texto en el historial. El detalle lleva el proyecto y el sujeto, nunca el texto.
const CommentDelete = "comment.delete"
