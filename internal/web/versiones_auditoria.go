package web

import (
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Cómo se leen en la auditoría las versiones que se escriben con un token (api/versiones_rehacer.go).
func init() {
	vbase.AuditText("release.create", textos.EntregaFAuditVerCreo)
	vbase.AuditText("release.publish", textos.EntregaFAuditVerPublico)
	vbase.AuditText("release.edit", textos.EntregaFAuditVerEdito)
	vbase.AuditText("release.delete_draft", textos.EntregaFAuditVerBorroBorrador)
	vbase.AuditText("release.restored", textos.EntregaFAuditVerRestauro)
	vbase.AuditText("release.rebuild", textos.EntregaFAuditVerRehizo)
}
