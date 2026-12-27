package web

import (
	"jighub/internal/audit"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.ProfileUpdated, textos.ComunidadPortalAuditPerfilCambiado)
	vbase.AuditText(audit.ProfileListCreated, textos.ComunidadPortalAuditListaPerfilCreada)
	vbase.AuditText(audit.ProfileListUpdated, textos.ComunidadPortalAuditListaPerfilCambiada)
	vbase.AuditText(audit.ProfileListDeleted, textos.ComunidadPortalAuditListaPerfilBorrada)
	vbase.AuditText(audit.OrgPageUpdated, textos.ComunidadPortalAuditPaginaOrgCambiada)
	vbase.AuditText(audit.OrgMemberListing, textos.ComunidadPortalAuditMiembroEnPagina)
}
