package web

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Tipos de issue de una organización (`/orgs/{org}/tipos-de-issue`): los administra quien administra la organización, también
// en un espacio personal. Para los demás la página no existe: los nombres sin usar no se ven desde fuera.
// docs/diseno/TIPOS-DE-ISSUE.md.

func (s *Server) routesIssueTypes(g *http.ServeMux) {
	const b = "/orgs/{org}/tipos-de-issue"
	g.HandleFunc("GET "+b, s.acct(s.orgTypes))
	g.HandleFunc("POST "+b, s.acct(s.orgTypeCreate))
	g.HandleFunc("POST "+b+"/{id}/editar", s.acct(s.orgTypeEdit))
	g.HandleFunc("POST "+b+"/{id}/borrar", s.acct(s.orgTypeDelete))
}

func (s *Server) loadOrgTypes(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if ok && !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, role, false
	}
	return org, role, ok
}

func (s *Server) orgTypes(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrgTypes(w, r, c)
	if !ok {
		return
	}
	list, err := s.issues.Types(r.Context(), org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesNNoLeerTipos.T(r.Context()), textos.IssuesNVuelveIntentar.T(r.Context()))
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.OrgTypesPage(vtrabajo.OrgTypesVM{OrgVM: s.orgBase(w, r, u, c, org, role, "tipos", textos.IssuesNTiposIssue.T(r.Context())), IssueTypes: list}))
}

func (s *Server) typeAudit(r *http.Request, c accounts.Caller, org store.Organization, action, id string) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "issue_type", ResourceID: id, IP: c.IP}.By(c.Actor))
}

// typeDone vuelve a la página con el aviso que toque.
func (s *Server) typeDone(w http.ResponseWriter, r *http.Request, org store.Organization, err error, ok string) {
	to := "/orgs/" + org.Slug + "/tipos-de-issue"
	for _, e := range []error{issues.ErrTypeName, issues.ErrTypeReserved, issues.ErrTypeColor, issues.ErrTypeTaken, issues.ErrTypeLimit, issues.ErrType} {
		if errors.Is(err, e) {
			s.avisoSet(w, "aviso", vbase.Capitalize(idioma.Mensaje(r.Context(), e))+".")
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
	}
	s.finish(w, r, to, err, ok)
}

func (s *Server) orgTypeCreate(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrgTypes(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	t, err := s.issues.CreateType(r.Context(), org.ID, formVal(r, "nombre"), formVal(r, "color"))
	if err == nil {
		s.typeAudit(r, c, org, audit.IssueTypeCreated, t.ID.String())
	}
	s.typeDone(w, r, org, err, textos.IssuesNTipoCreado.T(r.Context()))
}

func (s *Server) orgTypeEdit(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrgTypes(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.issues.UpdateType(r.Context(), org.ID, id, formVal(r, "nombre"), formVal(r, "color"))
	if err == nil {
		s.typeAudit(r, c, org, audit.IssueTypeUpdated, id.String())
	}
	s.typeDone(w, r, org, err, textos.IssuesNTipoGuardado.T(r.Context()))
}

func (s *Server) orgTypeDelete(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrgTypes(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.issues.DeleteType(r.Context(), org.ID, c.Actor, id)
	if err == nil {
		s.typeAudit(r, c, org, audit.IssueTypeDeleted, id.String())
	}
	s.typeDone(w, r, org, err, textos.IssuesNTipoBorrado.T(r.Context()))
}
