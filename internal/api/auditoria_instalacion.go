package api

// La auditoría de toda la instalación por la API: GET /api/v1/instance/audit-log y …/export, lo mismo que /admin/auditoria.
// Solo lectura, para quien la administra; el token tiene que llevar marcado org.audit.read.

import (
	"net/http"

	"jighub/internal/authz"
)

// instanceAuditReader pasa a quien puede leer la auditoría de la instalación; con false ya respondió.
func (a *API) instanceAuditReader(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "audit")
		return false
	}
	if t := c.actor.Token; t != nil && (!t.Permissions[authz.OrgAudit] || t.ListsProjects()) {
		a.deny(w, r, c, authz.OrgAudit, "instance", "audit")
		return false
	}
	return a.accountsReady(w)
}

func (a *API) instanceAuditLog(w http.ResponseWriter, r *http.Request, c caller) {
	if a.instanceAuditReader(w, r, c) {
		a.writeAuditPage(w, r, c, nil)
	}
}

func (a *API) instanceAuditLogExport(w http.ResponseWriter, r *http.Request, c caller) {
	if a.instanceAuditReader(w, r, c) {
		a.writeAuditFile(w, r, c, nil)
	}
}
