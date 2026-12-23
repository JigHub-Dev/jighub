package web

import (
	"jighub/internal/web/vistas/vbase"
)

// Cómo se leen en la auditoría las versiones que se escriben con un token (api/versiones_rehacer.go).
func init() {
	vbase.AuditLabels["release.create"] = "Creó una versión"
	vbase.AuditLabels["release.publish"] = "Publicó una versión"
	vbase.AuditLabels["release.edit"] = "Editó una versión"
	vbase.AuditLabels["release.delete_draft"] = "Borró un borrador de versión"
	vbase.AuditLabels["release.restored"] = "Sacó de la papelera algo de una versión"
	vbase.AuditLabels["release.rebuild"] = "Rehízo los archivos de una versión"
}
