package web

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Levantar a mano la marca de baja SCIM (Organización → Seguridad → Levantar una baja). La regla está en
// accounts/scim_levantar.go. No depende de poder configurar SCIM: la marca sigue ahí aunque ya no haya proveedor.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/seguridad/scim/bajas", s.acct(s.scimMarks))
		g.HandleFunc("POST /orgs/{org}/seguridad/scim/bajas", s.acct(s.fresh(s.scimMarkLift)))
	})
	auditLabels[audit.ScimMarkLifted] = "Levantó una marca de baja SCIM"
	auditLabels[audit.ScimMarkNotice] = "Un dueño levantó una marca de baja SCIM"
	auditKinds["scim_baja"] = "baja SCIM de"
}

// ScimMarksVM es la pantalla Levantar una baja SCIM.
type ScimMarksVM struct {
	OrgVM
	Action string
}

// scimMarksOrg carga la organización para quien es dueño de ella; la administración de la instalación, sin serlo, no pasa.
func (s *Server) scimMarksOrg(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok {
		return org, false
	}
	role, err := s.q.GetOrgMemberRole(r.Context(), store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar tu rol", "Vuelve a cargar la página.")
		return org, false
	}
	if role != string(authz.RoleOwner) {
		s.fail(w, r, http.StatusForbidden, "Solo un dueño de la organización puede levantar una baja", "Pídeselo a uno de sus dueños.")
		return org, false
	}
	return org, true
}

func (s *Server) scimMarks(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.scimMarksOrg(w, r, c)
	if !ok {
		return
	}
	base := s.orgBase(w, r, u, c, org, authz.RoleOwner, "seguridad", "Levantar una baja SCIM")
	seg := "/orgs/" + org.Slug + "/seguridad"
	base.Crumbs = []Crumb{{Label: "Organizaciones", Href: "/orgs"}, {Label: org.Name, Href: "/orgs/" + org.Slug}, {Label: "Seguridad", Href: seg}, {Label: "Levantar una baja SCIM"}}
	s.render(w, r, http.StatusOK, scimMarksPage(ScimMarksVM{OrgVM: base, Action: seg + "/scim/bajas"}))
}

func (s *Server) scimMarkLift(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, ok := s.scimMarksOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	lifted, err := s.accounts.LiftScimMark(r.Context(), c, org, formVal(r, "correo"))
	msg := "No había ninguna marca de baja vigente para ese correo en esta organización."
	if lifted {
		msg = "Marca de baja levantada. Los demás dueños reciben un aviso."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad/scim/bajas", err, msg)
}
