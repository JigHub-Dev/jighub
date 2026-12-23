package web

import (
	"jighub/internal/audit"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.ProfileUpdated] = "Cambió su perfil"
	vbase.AuditLabels[audit.ProfileListCreated] = "Creó una lista de su perfil"
	vbase.AuditLabels[audit.ProfileListUpdated] = "Cambió una lista de su perfil"
	vbase.AuditLabels[audit.ProfileListDeleted] = "Borró una lista de su perfil"
	vbase.AuditLabels[audit.OrgPageUpdated] = "Cambió la página de la organización"
	vbase.AuditLabels[audit.OrgMemberListing] = "Cambió si sale en la página de la organización"
}
