package web

import (
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.ProfileUpdated] = textos.ComunidadPortalAuditPerfilCambiado.En(idioma.ES)
	vbase.AuditLabels[audit.ProfileListCreated] = textos.ComunidadPortalAuditListaPerfilCreada.En(idioma.ES)
	vbase.AuditLabels[audit.ProfileListUpdated] = textos.ComunidadPortalAuditListaPerfilCambiada.En(idioma.ES)
	vbase.AuditLabels[audit.ProfileListDeleted] = textos.ComunidadPortalAuditListaPerfilBorrada.En(idioma.ES)
	vbase.AuditLabels[audit.OrgPageUpdated] = textos.ComunidadPortalAuditPaginaOrgCambiada.En(idioma.ES)
	vbase.AuditLabels[audit.OrgMemberListing] = textos.ComunidadPortalAuditMiembroEnPagina.En(idioma.ES)
}
