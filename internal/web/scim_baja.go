package web

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Levantar a mano la marca de baja SCIM (Organización → Seguridad → Levantar una baja). La regla está en
// accounts/scim_levantar.go. No depende de poder configurar SCIM: la marca sigue ahí aunque ya no haya proveedor.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/seguridad/scim/bajas", s.acct(s.scimMarks))
		g.HandleFunc("POST /orgs/{org}/seguridad/scim/bajas", s.acct(s.scimMarkLift))
	})
	vbase.AuditText(audit.ScimMarkLifted, textos.CuentasEmpresaScimBajaAudit)
	vbase.AuditText(audit.ScimMarkNotice, textos.CuentasEmpresaScimBajaAuditAviso)
	auditKindTexts["scim_baja"] = textos.CuentasEmpresaScimBajaTipo
	auditKinds["scim_baja"] = textos.CuentasEmpresaScimBajaTipo.En(idioma.ES)
}

// scimMarksOrg carga la organización para quien es dueño de ella; la administración de la instalación, sin serlo, no pasa.
func (s *Server) scimMarksOrg(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok {
		return org, false
	}
	role, err := s.q.GetOrgMemberRole(r.Context(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaScimBajaSinRol.T(r.Context()), textos.CuentasEmpresaScimBajaRecarga.T(r.Context()))
		return org, false
	}
	if role != string(authz.RoleOwner) {
		s.fail(w, r, http.StatusForbidden, textos.CuentasEmpresaScimBajaSoloDueno.T(r.Context()), textos.CuentasEmpresaScimBajaPideselo.T(r.Context()))
		return org, false
	}
	return org, true
}

func (s *Server) scimMarks(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.scimMarksOrg(w, r, c)
	if !ok {
		return
	}
	base := s.orgBase(w, r, u, c, org, authz.RoleOwner, "seguridad", textos.CuentasEmpresaScimBajaTitulo.T(r.Context()))
	seg := "/orgs/" + org.Slug + "/seguridad"
	base.Crumbs = []vbase.Crumb{{Label: textos.ComunOrganizaciones.T(r.Context()), Href: "/orgs"}, {Label: org.Name, Href: "/orgs/" + org.Slug}, {Label: textos.CuentasEmpresaScimSeg.T(r.Context()), Href: seg}, {Label: textos.CuentasEmpresaScimBajaTitulo.T(r.Context())}}
	s.render(w, r, http.StatusOK, vcuentas.ScimMarksPage(vcuentas.ScimMarksVM{OrgVM: base, Action: seg + "/scim/bajas"}))
}

func (s *Server) scimMarkLift(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.scimMarksOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	lifted, err := s.accounts.LiftScimMark(r.Context(), c, org, formVal(r, "correo"))
	msg := textos.CuentasEmpresaScimBajaSinMarca.T(r.Context())
	if lifted {
		msg = textos.CuentasEmpresaScimBajaLevantada.T(r.Context())
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad/scim/bajas", err, msg)
}
