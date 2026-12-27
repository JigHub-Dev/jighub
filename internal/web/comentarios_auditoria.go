package web

import (
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Cómo se lee en la auditoría el borrado de un comentario propio con un token (api/comentarios_borrar.go).
func init() {
	vbase.AuditLabels[audit.CommentDelete] = textos.OrgBAuditBorroComentario.En(idioma.ES)
}
