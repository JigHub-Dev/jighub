package web

import "jighub/internal/audit"

func init() {
	auditLabels[audit.ProfileUpdated] = "Cambió su perfil"
	auditLabels[audit.ProfileListCreated] = "Creó una lista de su perfil"
	auditLabels[audit.ProfileListUpdated] = "Cambió una lista de su perfil"
	auditLabels[audit.ProfileListDeleted] = "Borró una lista de su perfil"
	auditLabels[audit.OrgPageUpdated] = "Cambió la página de la organización"
	auditLabels[audit.OrgMemberListing] = "Cambió si sale en la página de la organización"
}
