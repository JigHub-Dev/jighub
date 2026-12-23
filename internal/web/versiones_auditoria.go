package web

// Cómo se leen en la auditoría las versiones que se escriben con un token (api/versiones_rehacer.go).
func init() {
	auditLabels["release.create"] = "Creó una versión"
	auditLabels["release.publish"] = "Publicó una versión"
	auditLabels["release.edit"] = "Editó una versión"
	auditLabels["release.delete_draft"] = "Borró un borrador de versión"
	auditLabels["release.restored"] = "Sacó de la papelera algo de una versión"
	auditLabels["release.rebuild"] = "Rehízo los archivos de una versión"
}
