package web

import "jighub/internal/audit"

// Cómo se lee en la auditoría el borrado de un comentario propio con un token (api/comentarios_borrar.go).
func init() {
	auditLabels[audit.CommentDelete] = "Borró un comentario propio"
}
